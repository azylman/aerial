package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSlug(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		slug    string
		wantErr bool
	}{
		{name: "single char", slug: "a", wantErr: false},
		{name: "single digit", slug: "0", wantErr: false},
		{name: "alphanumeric with hyphens", slug: "dashboard-v2-preview", wantErr: false},
		{name: "max length 64", slug: strings.Repeat("a", 64), wantErr: false},
		{name: "empty", slug: "", wantErr: true},
		{name: "too long 65", slug: strings.Repeat("a", 65), wantErr: true},
		{name: "leading hyphen", slug: "-abc", wantErr: true},
		{name: "uppercase", slug: "Dashboard", wantErr: true},
		{name: "underscore", slug: "my_preview", wantErr: true},
		{name: "slash traversal", slug: "../etc", wantErr: true},
		{name: "dot", slug: "a.b", wantErr: true},
		{name: "whitespace", slug: "my preview", wantErr: true},
		{name: "reserved storybook", slug: "storybook", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateSlug(tc.slug)
			if tc.wantErr {
				require.ErrorIs(t, err, ErrInvalidSlug)
				return
			}
			assert.NoError(t, err)
		})
	}
}
