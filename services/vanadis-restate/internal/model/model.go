// Package model holds the shared leaf build, chunk, and state types for
// vanadis-restate. It imports no sibling internal package.
package model

import (
	"fmt"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/prwire"
)

// VanadisBuild is the shared build-plan wire type; see pkg/buildplan.
type VanadisBuild = buildplan.VanadisBuild

// VanadisChunk is the shared chunk wire type; see pkg/buildplan.
type VanadisChunk = buildplan.VanadisChunk

// BuildObjectState represents the authoritative K/V state for a Vanadis build managed by BuildObject.
type BuildObjectState struct {
	TerminalNotified bool            `json:"terminal_notified,omitempty"`
	Build            VanadisBuild    `json:"build"`
	Chunks           []VanadisChunk  `json:"chunks"`
	Launched         map[string]bool `json:"launched,omitempty"`
	// FailureNotified records chunk failures (failureNotifyKey) that already
	// woke the thread, so each failure wakes it exactly once.
	FailureNotified map[string]bool `json:"failure_notified,omitempty"`
	// FailureIsolation marks a build transitioned under failure isolation: a
	// failed chunk blocks only its dependents. Failed builds without it are
	// legacy pauses that resume only through an explicit retry.
	FailureIsolation bool `json:"failure_isolation,omitempty"`
	// WidgetSynced records that the last card upsert for this state succeeded,
	// so unchanged reconciles skip redundant upserts while failed syncs retry.
	WidgetSynced bool `json:"widget_synced,omitempty"`
}

// FailChunkRequest carries the chunk and reason for failing a chunk.
type FailChunkRequest = buildplan.FailChunkRequest

// FailChunkResponse represents the result of failing a chunk.
type FailChunkResponse = buildplan.FailChunkResponse

// AttachChunkPRResponse represents the result of attaching a PR to a chunk or standalone build.
type AttachChunkPRResponse = buildplan.AttachChunkPRResponse

// SteerChunkRequest represents a request to inject a mid-turn steering prompt into an active chunk.
type SteerChunkRequest = buildplan.SteerChunkRequest

// SteerChunkResult reports the result of steering an active chunk.
type SteerChunkResult = buildplan.SteerChunkResult

// ErrInvalidBuildInput reports malformed build or chunk input; see pkg/buildplan.
var ErrInvalidBuildInput = buildplan.ErrInvalidBuildInput

// IsTerminalBuildStatus reports whether a build status is terminal; see pkg/buildplan.
var IsTerminalBuildStatus = buildplan.IsTerminalBuildStatus

// ActionDispatchID identifies the launch turn dispatch for a chunk.
func ActionDispatchID(chunk VanadisChunk) string {
	return fmt.Sprintf("vanadis-%s-turn-%d", chunk.ID, chunk.StallNudges)
}

// CleanRepoName strips any owner prefix from a repo reference.
func CleanRepoName(repo string) string {
	return prwire.CleanRepoName(repo)
}

// NormalizeDiscordThreadID canonicalizes a Discord thread or channel marker.
func NormalizeDiscordThreadID(s string) string {
	return discordutil.NormalizeThreadID(s)
}

// ExtractChunkIDFromBranch recovers the Vanadis chunk ID encoded in a
// feat/<repo>-pr-vanadis-<chunk>-<6hex> branch name, or "" when absent.
func ExtractChunkIDFromBranch(repo, branch string) string {
	return prwire.ExtractChunkIDFromBranch(repo, branch)
}

// ExtractTargetIDFromBranch recovers the 17-20 digit Discord snowflake encoded
// in a feat/<repo>-pr-t<target_id>-<6hex>, feat/<repo>-pr-vanadis-<chunk>-t<target_id>-<6hex>,
// or feat/<repo>-pr-...-t<target_id>-<6hex> branch name, or "" when absent.
func ExtractTargetIDFromBranch(repo, branch string) string {
	return prwire.ExtractTargetIDFromBranch(repo, branch)
}
