package prwire

import (
	"strings"

	"github.com/azylman/aerial/pkg/discordutil"
)

const vanadisBranchInfix = "vanadis-"

// IsValidChunkID reports whether id is a valid chunk identifier (1-120 ASCII
// letters, digits, hyphens, or underscores).
func IsValidChunkID(id string) bool {
	id = strings.TrimSpace(id)
	if len(id) < 1 || len(id) > 120 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// splitAerialBranchSuffix strips the feat/<repo>-pr-<infix> prefix and the
// trailing -<6hex> build tag from branch, returning the middle remainder.
func splitAerialBranchSuffix(repo, branch, infix string) (string, bool) {
	repoName := strings.TrimSuffix(CleanRepoName(repo), ".git")
	if repoName == "" {
		return "", false
	}
	clean := strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/")
	after, ok := strings.CutPrefix(clean, "feat/"+repoName+"-pr-"+infix)
	if !ok {
		return "", false
	}
	remainder, suffix, hasSuffix := strings.CutLast(after, "-")
	if !hasSuffix || len(suffix) != 6 {
		return "", false
	}
	for i := range suffix {
		if !isHexDigit(suffix[i]) {
			return "", false
		}
	}
	return remainder, true
}

// ExtractChunkIDFromBranch recovers the Vanadis chunk ID encoded in a
// feat/<repo>-pr-vanadis-<chunk>[-t<target_id>]-<6hex> branch name, or "" when absent.
func ExtractChunkIDFromBranch(repo, branch string) string {
	chunkID, ok := splitAerialBranchSuffix(repo, branch, vanadisBranchInfix)
	if !ok {
		return ""
	}
	if prefix, candidate, cut := strings.CutLast(chunkID, "-t"); cut && discordutil.IsSnowflake(candidate) {
		chunkID = prefix
	}
	if !IsValidChunkID(chunkID) {
		return ""
	}
	return chunkID
}

// ExtractTargetIDFromBranch recovers the 17-20 digit Discord snowflake encoded
// in a feat/<repo>-pr-t<target_id>-<6hex> or feat/<repo>-pr-...-t<target_id>-<6hex>
// branch name, or "" when absent.
func ExtractTargetIDFromBranch(repo, branch string) string {
	remainder, ok := splitAerialBranchSuffix(repo, branch, "")
	if !ok {
		return ""
	}
	if rest, found := strings.CutPrefix(remainder, "t"); found && discordutil.IsSnowflake(rest) {
		return rest
	}
	if _, candidate, cut := strings.CutLast(remainder, "-t"); cut && discordutil.IsSnowflake(candidate) {
		return candidate
	}
	return ""
}
