package vm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"
)

type coreImagesLockfile struct {
	Tags map[string]string `json:"tags"`
}

func (d *LimaDriver) fetchSetupWizardImageSHA(ctx context.Context) (string, error) {
	lockfileURL := strings.TrimSpace(d.coreImagesURL)
	if lockfileURL == "" {
		lockfileURL = defaultCoreImagesURL
	}
	parsed, err := url.Parse(lockfileURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", oops.In(errDomain).With("url", lockfileURL).New("core-images.json URL must be a valid https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lockfileURL, http.NoBody)
	if err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "build core-images.json request")
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "fetch core-images.json")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		return "", oops.In(errDomain).With("url", lockfileURL).With("status_code", resp.StatusCode).Errorf("core-images.json returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCoreImagesBodyBytes+1))
	if err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "read core-images.json")
	}
	if len(body) > maxCoreImagesBodyBytes {
		return "", oops.In(errDomain).With("url", lockfileURL).New("core-images.json exceeds 1 MiB limit")
	}
	var lockfile coreImagesLockfile
	if err := json.Unmarshal(body, &lockfile); err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "decode core-images.json")
	}
	sha := lockfile.Tags["TAG_AERIAL_SETUP_WIZARD"]
	if sha == "" {
		return "", oops.In(errDomain).With("url", lockfileURL).New("missing TAG_AERIAL_SETUP_WIZARD in core-images.json")
	}
	if !corePinSHAPattern.MatchString(sha) {
		return "", oops.In(errDomain).With("url", lockfileURL).With("tag_value", sha).New("invalid TAG_AERIAL_SETUP_WIZARD SHA in core-images.json")
	}
	return sha, nil
}

func (d *LimaDriver) probeCorePinReady(ctx context.Context, origin, corePinURL string) (bool, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, corePinURL, http.NoBody)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", origin)
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return false, 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable {
		return false, resp.StatusCode, nil
	}
	return true, resp.StatusCode, nil
}

func (d *LimaDriver) waitForCorePinReady(ctx context.Context, origin, corePinURL string) error {
	timeout := d.healthTimeout
	if timeout <= 0 || timeout > defaultBootstrapTimeout {
		timeout = defaultBootstrapTimeout
	}
	pollInterval := d.healthPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultHealthPollInterval
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ready, lastStatus, lastErr := d.probeCorePinReady(pollCtx, origin, corePinURL)
	if ready {
		d.emitLog("setup-wizard /api/updates/core-pin is ready")
		return nil
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			if lastErr != nil {
				return oops.In(errDomain).
					With("core_pin_url", corePinURL).
					With("last_status", lastStatus).
					Wrapf(pollCtx.Err(), "timed out waiting for setup-wizard /api/updates/core-pin after legacy bootstrap: %v", lastErr)
			}
			return oops.In(errDomain).
				With("core_pin_url", corePinURL).
				With("last_status", lastStatus).
				Wrapf(pollCtx.Err(), "timed out waiting for setup-wizard /api/updates/core-pin after legacy bootstrap")
		case <-ticker.C:
			ready, lastStatus, lastErr = d.probeCorePinReady(pollCtx, origin, corePinURL)
			if ready {
				d.emitLog("setup-wizard /api/updates/core-pin is ready")
				return nil
			}
		}
	}
}

const (
	legacyBootstrapSuspendAnnotation = "aerial.dev/legacy-bootstrap-suspend"
	legacyBootstrapSuspendPatch      = `{"spec":{"suspend":true},"metadata":{"annotations":{"aerial.dev/legacy-bootstrap-suspend":"true"}}}`
	legacyBootstrapResumePatch       = `{"spec":{"suspend":false},"metadata":{"annotations":{"aerial.dev/legacy-bootstrap-suspend":null}}}`
)

var (
	// Suspend aerial-config before aerial-core so aerial-config cannot server-side-apply
	// k8s/cluster-overrides.yaml and strip spec.suspend from aerial-core mid-bootstrap.
	legacyBootstrapSuspendOrder = []string{"aerial-config", "aerial-core"}
	// Resume aerial-core before aerial-config so both marked suspensions are cleared cleanly.
	legacyBootstrapResumeOrder = []string{"aerial-core", "aerial-config"}
)

func isK8sNotFound(stderr []byte, err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(string(stderr) + " " + err.Error())
	return strings.Contains(msg, "notfound") || strings.Contains(msg, "not found")
}

func (d *LimaDriver) readKustomizationSuspendState(ctx context.Context, name string) (exists, suspended, marked bool, err error) {
	stdout, stderr, runErr := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"get", "kustomization", name,
		"-o", `jsonpath={.spec.suspend}|{.metadata.annotations.aerial\.dev/legacy-bootstrap-suspend}`,
	)
	if runErr != nil {
		if isK8sNotFound(stderr, runErr) {
			return false, false, false, nil
		}
		return false, false, false, runErr
	}
	parts := strings.SplitN(strings.TrimSpace(string(stdout)), "|", 2)
	suspended = len(parts) > 0 && strings.EqualFold(strings.TrimSpace(parts[0]), "true")
	marked = len(parts) > 1 && strings.EqualFold(strings.TrimSpace(parts[1]), "true")
	return true, suspended, marked, nil
}

func (d *LimaDriver) patchKustomization(ctx context.Context, name, patch string) (bool, error) {
	_, stderr, err := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"patch", "kustomization", name,
		"--type=merge", "-p", patch,
	)
	if err != nil {
		if isK8sNotFound(stderr, err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ResumeCoreReconciliation resumes Flux reconciliation of kustomization/aerial-core and
// kustomization/aerial-config only when a legacy bootstrap run marked them via
// aerial.dev/legacy-bootstrap-suspend=true, preserving any operator-initiated suspension
// and ignoring missing Flux resources. Confirmed patch failures take precedence over
// ErrCoreSuspendStateRead so callers always emit manual recovery guidance when a resume patch fails.
func (d *LimaDriver) ResumeCoreReconciliation(ctx context.Context) error {
	var readErrs, patchErrs []error
	for _, name := range legacyBootstrapResumeOrder {
		exists, _, marked, err := d.readKustomizationSuspendState(ctx, name)
		if err != nil {
			readErrs = append(readErrs, oops.In(errDomain).With("kustomization", name).Wrapf(err, "read Flux %s suspension state", name))
			continue
		}
		if !exists || !marked {
			continue
		}
		if _, err := d.patchKustomization(ctx, name, legacyBootstrapResumePatch); err != nil {
			patchErrs = append(patchErrs, oops.In(errDomain).With("kustomization", name).Wrapf(err, "resume Flux %s reconciliation", name))
		}
	}
	if len(patchErrs) > 0 {
		return errors.Join(append(patchErrs, readErrs...)...)
	}
	if len(readErrs) > 0 {
		return errors.Join(ErrCoreSuspendStateRead, errors.Join(readErrs...))
	}
	return nil
}

// BootstrapLegacySetupWizard upgrades a pre-core-pin setup-wizard deployment in place by fetching
// the pinned TAG_AERIAL_SETUP_WIZARD SHA from core-images.json, temporarily suspending Flux
// kustomization/aerial-config (so it cannot clear suspension on aerial-core via cluster-overrides)
// and kustomization/aerial-core when they are not already suspended (marking each with
// aerial.dev/legacy-bootstrap-suspend=true so later runs can recover even after crashes),
// updating the deployment image via kubectl, waiting for rollout completion, and polling
// /api/updates/core-pin until it stops returning HTTP 404. Callers implementing
// CoreReconcileResumer should invoke ResumeCoreReconciliation once the core-pin update finishes.
func (d *LimaDriver) BootstrapLegacySetupWizard(ctx context.Context) (retErr error) {
	sha, err := d.fetchSetupWizardImageSHA(ctx)
	if err != nil {
		return err
	}
	imageRef := setupWizardImagePrefix + sha
	d.emitProgress("updating_wizard", "Updating setup wizard...", "Upgrading legacy setup-wizard deployment...")
	d.emitLog("Bootstrapping legacy setup-wizard deployment to " + imageRef)

	var suspended bool
	for _, name := range legacyBootstrapSuspendOrder {
		exists, alreadySuspended, marked, stateErr := d.readKustomizationSuspendState(ctx, name)
		switch {
		case stateErr != nil:
			d.emitLog("Warning: failed to read Flux " + name + " suspension state before legacy setup-wizard bootstrap: " + stateErr.Error())
		case exists && !alreadySuspended:
			patched, suspendErr := d.patchKustomization(ctx, name, legacyBootstrapSuspendPatch)
			if suspendErr != nil {
				d.emitLog("Warning: failed to suspend Flux " + name + " before legacy setup-wizard bootstrap: " + suspendErr.Error())
			} else if patched {
				suspended = true
			}
		case exists && alreadySuspended && !marked:
			d.emitLog("Flux " + name + " is already suspended by operator; leaving suspension state untouched")
		}
	}
	if suspended {
		defer func() {
			if retErr != nil {
				resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), CoreReconcileResumeTimeout)
				defer cancel()
				if resumeErr := d.ResumeCoreReconciliation(resumeCtx); resumeErr != nil {
					d.emitLog("Warning: failed to resume Flux reconciliation after bootstrap error: " + resumeErr.Error())
				}
			}
		}()
	}

	if _, _, err := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "default",
		"set", "image", "deployment/setup-wizard", "setup-wizard="+imageRef,
	); err != nil {
		return oops.In(errDomain).Wrapf(err, "bootstrap legacy setup-wizard image")
	}
	if _, _, err := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "default",
		"rollout", "status", "deployment/setup-wizard", "--timeout=180s",
	); err != nil {
		return oops.In(errDomain).Wrapf(err, "wait for legacy setup-wizard rollout")
	}

	rawWizardURL, err := d.ReadWizardURL(ctx)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read setup-wizard URL after legacy bootstrap")
	}
	parsed, err := url.Parse(strings.TrimSpace(rawWizardURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return oops.In(errDomain).
			With("wizard_url", RedactWizardURL(rawWizardURL)).
			New("invalid setup-wizard URL after legacy bootstrap")
	}
	origin := parsed.Scheme + "://" + parsed.Host
	corePinURL := (&url.URL{
		Scheme: parsed.Scheme,
		Host:   parsed.Host,
		Path:   "/api/updates/core-pin",
	}).String()
	return d.waitForCorePinReady(ctx, origin, corePinURL)
}
