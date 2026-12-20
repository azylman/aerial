package server

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestReconcileBuiltinRoutines(t *testing.T) {
	t.Parallel()

	allKeysJSON, err := json.Marshal(haroclient.BuiltinProactiveRoutineKeys())
	require.NoError(t, err)

	tests := []struct {
		name               string
		wizardState        map[string][]byte
		haroDefaultChannel string
		haroSeedErr        error
		configYAML         string
		wantDone           bool
		wantSeedCalls      int
		wantChannelID      string
		wantTimezone       string
		wantAlreadySeeded  map[string]bool
		wantPersisted      []string
	}{
		{
			name:          "unbootstrapped cluster with no channel ID is a clean no-op",
			wizardState:   map[string][]byte{},
			wantDone:      true,
			wantSeedCalls: 0,
		},
		{
			name: "all builtin keys already seeded short-circuits without calling haro",
			wizardState: map[string][]byte{
				discordDefaultChannelIDKey: []byte("123456789012345678"),
				seededBuiltinRoutinesKey:   allKeysJSON,
			},
			haroSeedErr:   errors.New("should not be called"),
			wantDone:      true,
			wantSeedCalls: 0,
			wantPersisted: haroclient.BuiltinProactiveRoutineKeys(),
		},
		{
			name: "bootstrapped cluster upgrades with net-new routines using wizard state channel and config timezone",
			wizardState: map[string][]byte{
				discordDefaultChannelIDKey: []byte("123456789012345678"),
				seededBuiltinRoutinesKey:   []byte(`["inbox_heartbeat","trip_prep"]`),
			},
			configYAML:        "timezone: America/Los_Angeles\n",
			wantDone:          true,
			wantSeedCalls:     1,
			wantChannelID:     "123456789012345678",
			wantTimezone:      "America/Los_Angeles",
			wantAlreadySeeded: map[string]bool{"inbox_heartbeat": true, "trip_prep": true},
			wantPersisted:     haroclient.BuiltinProactiveRoutineKeys(),
		},
		{
			name:               "falls back to haro default channel when wizard state lacks channel ID and config has no timezone",
			wizardState:        map[string][]byte{},
			haroDefaultChannel: "987654321098765432",
			wantDone:           true,
			wantSeedCalls:      1,
			wantChannelID:      "987654321098765432",
			wantTimezone:       "",
			wantAlreadySeeded:  map[string]bool{},
			wantPersisted:      haroclient.BuiltinProactiveRoutineKeys(),
		},
		{
			name: "corrupt seeded state JSON is tolerated as empty set",
			wizardState: map[string][]byte{
				discordDefaultChannelIDKey: []byte("123456789012345678"),
				seededBuiltinRoutinesKey:   []byte(`{not-json`),
			},
			configYAML:        ":::invalid-yaml",
			wantDone:          true,
			wantSeedCalls:     1,
			wantChannelID:     "123456789012345678",
			wantTimezone:      "",
			wantAlreadySeeded: map[string]bool{},
			wantPersisted:     haroclient.BuiltinProactiveRoutineKeys(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stateCopy := make(map[string][]byte, len(tc.wizardState))
			for k, v := range tc.wizardState {
				stateCopy[k] = append([]byte(nil), v...)
			}
			k8s := &fakeK8s{
				wizardState: stateCopy,
				modeInfo: k8sboot.ModeInfo{
					ConfigRepoURL: "https://github.com/org/aerial-config.git",
				},
			}
			haro := &fakeHaro{
				defaultChannelID: tc.haroDefaultChannel,
				seedErr:          tc.haroSeedErr,
			}
			gh := &fakeGitHubApp{
				existingFiles: map[string]string{configYAMLPath: tc.configYAML},
			}
			srv := NewServer(Deps{
				K8s:                     k8s,
				Haro:                    haro,
				GitHubApp:               gh,
				GitHubAppID:             11,
				GitHubAppInstallationID: 22,
				GitHubAppPrivateKeyPEM:  "fake-pem",
			})

			done, err := srv.ReconcileBuiltinRoutines(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantDone, done)
			assert.Equal(t, tc.wantSeedCalls, haro.seedCalls)
			if tc.wantSeedCalls > 0 {
				assert.Equal(t, tc.wantChannelID, haro.lastSeedOpts.ChannelID)
				assert.Equal(t, tc.wantTimezone, haro.lastSeedOpts.Timezone)
				assert.Equal(t, tc.wantAlreadySeeded, haro.lastAlreadySeeded)
			}

			if tc.wantPersisted != nil {
				raw, ok := k8s.wizardState[seededBuiltinRoutinesKey]
				require.True(t, ok, "expected SEEDED_BUILTIN_ROUTINES to be persisted")
				var got []string
				require.NoError(t, json.Unmarshal(raw, &got))
				assert.Equal(t, tc.wantPersisted, got)
			} else {
				assert.NotContains(t, k8s.wizardState, seededBuiltinRoutinesKey)
			}
		})
	}
}

func TestReconcileBuiltinRoutines_TransientErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		wizardState       map[string][]byte
		getWizardStateErr error
		applyWizardErr    error
		haroDefaultErr    error
		haroSeedErr       error
		configReadErr     error
		wantErrContains   string
		wantSeedCalls     int
	}{
		{
			name: "transient haro seed error returns done=false without persisting state",
			wizardState: map[string][]byte{
				discordDefaultChannelIDKey: []byte("123456789012345678"),
			},
			haroSeedErr:     errors.New("haro connection refused"),
			wantErrContains: "seed built-in proactive routines",
			wantSeedCalls:   1,
		},
		{
			name:              "transient k8s get wizard state error returns done=false",
			getWizardStateErr: errors.New("apiserver unavailable"),
			wantErrContains:   "read wizard state",
			wantSeedCalls:     0,
		},
		{
			name:            "transient haro default channel error returns done=false",
			wizardState:     map[string][]byte{},
			haroDefaultErr:  errors.New("haro unavailable"),
			wantErrContains: "resolve default discord channel from haro",
			wantSeedCalls:   0,
		},
		{
			name: "transient github config.yaml read error returns done=false without seeding",
			wizardState: map[string][]byte{
				discordDefaultChannelIDKey: []byte("123456789012345678"),
			},
			configReadErr:   errors.New("github unavailable"),
			wantErrContains: "read config.yaml for routine seeding timezone",
			wantSeedCalls:   0,
		},
		{
			name: "transient k8s apply wizard state error returns done=false",
			wizardState: map[string][]byte{
				discordDefaultChannelIDKey: []byte("123456789012345678"),
			},
			applyWizardErr:  errors.New("secret write failed"),
			wantErrContains: "persist seeded built-in routines",
			wantSeedCalls:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			k8s := &fakeK8s{
				wizardState:         tc.wizardState,
				getWizardStateErr:   tc.getWizardStateErr,
				applyWizardStateErr: tc.applyWizardErr,
				modeInfo: k8sboot.ModeInfo{
					ConfigRepoURL: "https://github.com/org/aerial-config.git",
				},
			}
			haro := &fakeHaro{
				defaultChannelErr: tc.haroDefaultErr,
				seedErr:           tc.haroSeedErr,
			}
			gh := &fakeGitHubApp{
				readErr: tc.configReadErr,
			}
			srv := NewServer(Deps{
				K8s:                     k8s,
				Haro:                    haro,
				GitHubApp:               gh,
				GitHubAppID:             11,
				GitHubAppInstallationID: 22,
				GitHubAppPrivateKeyPEM:  "fake-pem",
			})

			done, err := srv.ReconcileBuiltinRoutines(t.Context())
			assert.False(t, done)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErrContains)
			assert.Equal(t, tc.wantSeedCalls, haro.seedCalls)
			assert.NotContains(t, k8s.wizardState, seededBuiltinRoutinesKey)
		})
	}
}

func TestReconcileBuiltinRoutines_NilDeps(t *testing.T) {
	t.Parallel()

	srvNoK8s := NewServer(Deps{Haro: &fakeHaro{}})
	done, err := srvNoK8s.ReconcileBuiltinRoutines(t.Context())
	require.NoError(t, err)
	assert.True(t, done)

	srvNoHaro := NewServer(Deps{K8s: &fakeK8s{}})
	done, err = srvNoHaro.ReconcileBuiltinRoutines(t.Context())
	require.NoError(t, err)
	assert.True(t, done)
}

type flakyHaro struct {
	fakeHaro

	failFirst int32
	calls     atomic.Int32
}

func (f *flakyHaro) SeedNewProactiveRoutines(ctx context.Context, opts haroclient.RoutineScheduleOptions, alreadySeeded map[string]bool) ([]string, error) {
	n := f.calls.Add(1)
	if n <= f.failFirst {
		return nil, errors.New("transient startup race")
	}
	return f.fakeHaro.SeedNewProactiveRoutines(ctx, opts, alreadySeeded)
}

func TestRunRoutineAutoSeeder_RetriesUntilSuccess(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			discordDefaultChannelIDKey: []byte("123456789012345678"),
		},
	}
	haro := &flakyHaro{failFirst: 2}
	srv := NewServer(Deps{K8s: k8s, Haro: haro})

	srv.runRoutineAutoSeeder(t.Context(), time.Millisecond, 10*time.Millisecond, 5)

	assert.Equal(t, int32(3), haro.calls.Load())
	assert.Contains(t, k8s.wizardState, seededBuiltinRoutinesKey)
}

func TestRunRoutineAutoSeeder_CapsBackoffAndRidesOutColdBoot(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			discordDefaultChannelIDKey: []byte("123456789012345678"),
		},
	}
	haro := &flakyHaro{failFirst: 7}
	srv := NewServer(Deps{K8s: k8s, Haro: haro})

	start := time.Now()
	srv.runRoutineAutoSeeder(t.Context(), 5*time.Millisecond, 10*time.Millisecond, 10)
	elapsed := time.Since(start)

	assert.Equal(t, int32(8), haro.calls.Load())
	assert.Contains(t, k8s.wizardState, seededBuiltinRoutinesKey)
	// Without the 10ms cap, 7 retries starting at 5ms would sleep
	// 5+10+20+40+80+160+320 = 635ms. With the cap it sleeps 5+6*10 = 65ms.
	assert.Less(t, elapsed, 400*time.Millisecond)
}

func TestRunRoutineAutoSeeder_ExhaustsRetriesWithoutPanic(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			discordDefaultChannelIDKey: []byte("123456789012345678"),
		},
	}
	haro := &flakyHaro{failFirst: 10}
	srv := NewServer(Deps{K8s: k8s, Haro: haro})

	srv.runRoutineAutoSeeder(t.Context(), time.Millisecond, 10*time.Millisecond, 3)

	assert.Equal(t, int32(3), haro.calls.Load())
	assert.NotContains(t, k8s.wizardState, seededBuiltinRoutinesKey)
}

func TestRunRoutineAutoSeeder_CancelsCleanly(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			discordDefaultChannelIDKey: []byte("123456789012345678"),
		},
	}
	haro := &flakyHaro{failFirst: 10}
	srv := NewServer(Deps{K8s: k8s, Haro: haro})

	ctx, cancel := context.WithCancel(t.Context())
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		srv.runRoutineAutoSeeder(ctx, time.Hour, time.Hour, 5)
	}()

	require.Eventually(t, func() bool {
		return haro.calls.Load() == 1
	}, 2*time.Second, 5*time.Millisecond)
	cancel()

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		require.Fail(t, "auto-seeder goroutine did not exit on context cancellation")
	}
}

type flakyGitHubApp struct {
	fakeGitHubApp

	failFirst int32
	calls     atomic.Int32
}

func (f *flakyGitHubApp) ReadFile(ctx context.Context, opts githubapp.ConfigPROptions, filePath string) (string, bool, error) {
	if f.calls.Add(1) <= f.failFirst {
		return "", false, errors.New("transient github outage")
	}
	return f.fakeGitHubApp.ReadFile(ctx, opts, filePath)
}

func TestRunRoutineAutoSeeder_RetriesTransientGitHubReadForTimezone(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			discordDefaultChannelIDKey: []byte("123456789012345678"),
		},
		modeInfo: k8sboot.ModeInfo{
			ConfigRepoURL: "https://github.com/org/aerial-config.git",
		},
	}
	haro := &fakeHaro{}
	gh := &flakyGitHubApp{failFirst: 1}
	gh.existingFiles = map[string]string{configYAMLPath: "timezone: America/New_York\n"}
	srv := NewServer(Deps{
		K8s:                     k8s,
		Haro:                    haro,
		GitHubApp:               gh,
		GitHubAppID:             11,
		GitHubAppInstallationID: 22,
		GitHubAppPrivateKeyPEM:  "fake-pem",
	})

	srv.runRoutineAutoSeeder(t.Context(), time.Millisecond, 10*time.Millisecond, 5)

	assert.Equal(t, int32(2), gh.calls.Load())
	assert.Equal(t, 1, haro.seedCalls)
	assert.Equal(t, "America/New_York", haro.lastSeedOpts.Timezone)
	assert.Contains(t, k8s.wizardState, seededBuiltinRoutinesKey)
}
