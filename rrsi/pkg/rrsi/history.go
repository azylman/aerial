package rrsi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samber/oops"
)

// CandidateRecord represents a single provenance entry in ledger.jsonl.
type CandidateRecord struct {
	ID              string                 `json:"id"`
	ParentID        string                 `json:"parent_id,omitempty"`
	GitRef          string                 `json:"git_ref"`
	SkillName       string                 `json:"skill_name"`
	Hypothesis      string                 `json:"hypothesis"`
	TargetFailures  []string               `json:"target_failures,omitempty"`
	DiffSummary     string                 `json:"diff_summary,omitempty"`
	SkillBytes      int                    `json:"skill_bytes,omitempty"`
	EngineScores    map[string]EngineScore `json:"engine_scores"`
	Accepted        bool                   `json:"accepted"`
	RejectionReason string                 `json:"rejection_reason,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
}

// Ledger holds the loaded provenance records from an append-only ledger.jsonl file.
type Ledger struct {
	Path    string            `json:"path"`
	Records []CandidateRecord `json:"records"`
}

// LoadLedger reads and strictly validates all CandidateRecord lines from path.
// If path does not exist, an empty Ledger is returned without error.
func LoadLedger(path string) (ledger Ledger, err error) {
	if strings.TrimSpace(path) == "" {
		return Ledger{}, oops.In(errDomain).New("ledger path is required")
	}

	ledger = Ledger{Path: path}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ledger, nil
	}
	if err != nil {
		return Ledger{}, oops.In(errDomain).Errorf("open ledger %q: %w", path, err)
	}
	defer func() {
		if cErr := f.Close(); cErr != nil && err == nil {
			err = oops.In(errDomain).Errorf("close ledger %q: %w", path, cErr)
		}
	}()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var rec CandidateRecord
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rec); err != nil {
			return Ledger{}, oops.In(errDomain).Errorf("ledger %q line %d: %w", path, lineNum, err)
		}
		if err := validateCandidateRecord(rec); err != nil {
			return Ledger{}, oops.In(errDomain).Errorf("ledger %q line %d: %w", path, lineNum, err)
		}
		ledger.Records = append(ledger.Records, rec)
	}
	if err := scanner.Err(); err != nil {
		return Ledger{}, oops.In(errDomain).Errorf("scan ledger %q: %w", path, err)
	}
	return ledger, nil
}

// AppendLedger validates rec and appends it as a single atomic JSON line to path.
func AppendLedger(path string, rec CandidateRecord) error {
	if strings.TrimSpace(path) == "" {
		return oops.In(errDomain).New("ledger path is required")
	}
	if err := validateCandidateRecord(rec); err != nil {
		return oops.In(errDomain).Errorf("invalid candidate record: %w", err)
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	payload, err := json.Marshal(rec)
	if err != nil {
		return oops.In(errDomain).Errorf("marshal candidate record: %w", err)
	}
	payload = append(payload, '\n')

	if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
		return oops.In(errDomain).Errorf("create ledger dir: %w", mkErr)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return oops.In(errDomain).Errorf("open ledger %q for append: %w", path, err)
	}
	if _, wErr := f.Write(payload); wErr != nil {
		return oops.In(errDomain).Errorf("write ledger %q: %w", path, errors.Join(wErr, f.Close()))
	}
	if sErr := f.Sync(); sErr != nil {
		return oops.In(errDomain).Errorf("sync ledger %q: %w", path, errors.Join(sErr, f.Close()))
	}
	if cErr := f.Close(); cErr != nil {
		return oops.In(errDomain).Errorf("close ledger %q: %w", path, cErr)
	}
	return nil
}

func validateCandidateRecord(rec CandidateRecord) error {
	if strings.TrimSpace(rec.ID) == "" {
		return oops.In(errDomain).New("id is required")
	}
	if strings.TrimSpace(rec.GitRef) == "" {
		return oops.In(errDomain).New("git_ref is required")
	}
	if strings.TrimSpace(rec.SkillName) == "" {
		return oops.In(errDomain).New("skill_name is required")
	}
	return nil
}
