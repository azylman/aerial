// Package model holds Vanadis domain types, sentinel errors, and pure
// string/repo/branch helpers shared by the service packages.
package model

import (
	"errors"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/progresscard"
)

const errDomain = "vanadis.model"

type (
	// VanadisBuild represents a multi-chunk autonomous engineering build run.
	VanadisBuild = buildplan.VanadisBuild
	// VanadisChunk represents an individual ordered task chunk within a VanadisBuild.
	VanadisChunk = buildplan.VanadisChunk
	// SteerChunkRequest represents a request to inject a mid-turn steering prompt into an active or pending chunk.
	SteerChunkRequest = buildplan.SteerChunkRequest
	// SteerChunkResult reports the result of steering an active or pending chunk.
	SteerChunkResult = buildplan.SteerChunkResult
)

const (
	statusMerged    = "merged"
	statusRunning   = "running"
	statusPending   = "pending"
	statusCompleted = "completed"
	statusCancelled = "cancelled"
	statusQueued    = "queued"
	statusCoding    = "coding"
	statusPROpened  = "pr_opened"
	statusDeploying = "deploying"
	statusFailed    = "failed"
)

var (
	// ErrBuildNotFound indicates a requested VanadisBuild does not exist in PostgreSQL.
	ErrBuildNotFound = errors.New("vanadis build not found")
	// ErrChunkNotFound indicates a requested VanadisChunk does not exist in PostgreSQL.
	ErrChunkNotFound = errors.New("vanadis chunk not found")
	// ErrBuildConflict indicates a VanadisBuild or chunk state conflict (e.g. not running or not pending).
	ErrBuildConflict = errors.New("vanadis build state conflict")
	// ErrInvalidBuildInput indicates invalid inputs for a VanadisBuild or chunk mutation.
	ErrInvalidBuildInput = buildplan.ErrInvalidBuildInput

	// ValidateSteerChunkInput trims and validates that buildID, chunkRef, and prompt are all non-empty.
	ValidateSteerChunkInput = buildplan.ValidateSteerChunkInput
)

// VanadisBuildEntry represents a summarized VanadisBuild including overall queue state and chunk aggregates.
type VanadisBuildEntry struct {
	VanadisBuild

	QueueState      string         `json:"queue_state"`
	TotalChunks     int            `json:"total_chunks"`
	CompletedChunks int            `json:"completed_chunks"`
	RunningChunks   int            `json:"running_chunks"`
	PendingChunks   int            `json:"pending_chunks"`
	FailedChunks    int            `json:"failed_chunks"`
	Chunks          []VanadisChunk `json:"chunks"`
}

// ClassifyBuildQueueState computes the overall queue state ("running", "queued", or "completed") based on buildStatus and child chunks.
func ClassifyBuildQueueState(buildStatus string, chunks []VanadisChunk) string {
	switch strings.ToLower(strings.TrimSpace(buildStatus)) {
	case statusCompleted, statusMerged, statusFailed, statusCancelled, "canceled":
		return statusCompleted
	case statusRunning:
		for _, c := range chunks {
			if strings.ToLower(strings.TrimSpace(c.Status)) != statusPending {
				return statusRunning
			}
		}
		if len(chunks) > 0 {
			return statusQueued
		}
		return statusRunning
	default:
		return statusQueued
	}
}

// SummarizeBuildEntry constructs a VanadisBuildEntry with non-nil chunks, chunk status counts, and computed queue state.
func SummarizeBuildEntry(build VanadisBuild, chunks []VanadisChunk) VanadisBuildEntry {
	chunks = buildplan.NonNilSlice(chunks)
	var completed, running, pending, failed int
	for _, c := range chunks {
		switch strings.ToLower(strings.TrimSpace(c.Status)) {
		case statusCompleted, statusMerged:
			completed++
		case statusRunning, statusCoding, statusPROpened, statusDeploying:
			running++
		case statusFailed:
			failed++
		case statusPending:
			pending++
		}
	}
	return VanadisBuildEntry{
		VanadisBuild: build, QueueState: ClassifyBuildQueueState(build.Status, chunks),
		TotalChunks: len(chunks), CompletedChunks: completed, RunningChunks: running, PendingChunks: pending, FailedChunks: failed, Chunks: chunks,
	}
}

// CreateChunkInput defines a single chunk in a CreateBuildRequest.
type CreateChunkInput = buildplan.CreateChunkInput

// CreateBuildRequest defines the JSON request body for POST /builds.
type CreateBuildRequest struct {
	ID              string              `json:"id"`
	Agent           string              `json:"agent,omitempty"`
	ThreadID        string              `json:"thread_id"`
	Tier            int                 `json:"tier"`
	Title           string              `json:"title"`
	Objective       string              `json:"objective"`
	SharedContext   string              `json:"shared_context,omitempty"`
	StatusMessageID string              `json:"status_message_id,omitempty"`
	StartedAt       time.Time           `json:"started_at,omitempty"`
	PrepSteps       []progresscard.Step `json:"prep_steps,omitempty"`
	Quiet           bool                `json:"quiet"`
	Chunks          []CreateChunkInput  `json:"chunks"`
}

// ParseCreateBuildChunks validates raw chunk inputs and normalizes the build DAG.
func ParseCreateBuildChunks(buildID string, now time.Time, rawChunks []CreateChunkInput) ([]VanadisChunk, error) {
	chunks := make([]VanadisChunk, len(rawChunks))
	for i, c := range rawChunks {
		title, instructions := strings.TrimSpace(c.Title), strings.TrimSpace(c.Instructions)
		if title == "" || instructions == "" {
			return nil, oops.In(errDomain).Errorf("chunk[%d] title and instructions are required", i)
		}
		chunkID := buildplan.ScopeChunkID(buildID, c.ID, i)
		if !buildplan.IsValidVanadisChunkID(chunkID) {
			return nil, oops.In(errDomain).Errorf("chunks[%d].id must be 1..120 characters of [a-zA-Z0-9_-]", i)
		}
		mode, err := buildplan.NormalizeChunkMode(c.Mode)
		if err != nil {
			return nil, oops.In(errDomain).Errorf("chunk[%d] %w", i, err)
		}
		if valErr := buildplan.ValidateChunkModeAndRepo(i, c.Mode, c.Repo, c.TargetFiles, c.TargetSymbols); valErr != nil {
			return nil, valErr
		}
		repo := ""
		if mode == "pr" {
			repo = buildplan.TrimRepo(c.Repo)
		}
		effort, err := buildplan.NormalizeChunkEffort(c.Effort)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "chunk[%d] invalid effort", i)
		}
		chunks[i] = VanadisChunk{
			ID: chunkID, BuildID: buildID, ChunkIndex: i, Mode: mode,
			Repo: repo, Title: title, Instructions: instructions,
			TargetFiles: buildplan.NonNilSlice(c.TargetFiles), TargetSymbols: buildplan.NonNilSlice(c.TargetSymbols), Effort: effort,
			AcceptanceCriteria: buildplan.NonNilSlice(c.AcceptanceCriteria), Status: statusPending, DependsOn: c.DependsOn, CreatedAt: now, UpdatedAt: now,
		}
	}
	return buildplan.NormalizeAndValidateBuildDAG(chunks)
}

// ApplyScopedChunkIDs returns a copy of inputs with each chunk's ID and
// DependsOn updated to the canonical build-scoped values in chunks.
func ApplyScopedChunkIDs(inputs []CreateChunkInput, chunks []VanadisChunk) []CreateChunkInput {
	out := make([]CreateChunkInput, len(inputs))
	copy(out, inputs)
	for i := range out {
		if i < len(chunks) {
			out[i].ID = chunks[i].ID
			out[i].DependsOn = chunks[i].DependsOn
		}
	}
	return out
}
