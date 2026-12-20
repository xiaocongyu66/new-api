package constant

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeRelayPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{path: "/pg/chat/completions", want: "/v1/chat/completions"},
		{path: "/v1/chat/completions", want: "/v1/chat/completions"},
		{path: "/pg", want: "/pg"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeRelayPath(tt.path))
		})
	}
}

func TestNormalizeRelayURI(t *testing.T) {
	tests := []struct {
		uri  string
		want string
	}{
		{uri: "/pg/chat/completions", want: "/v1/chat/completions"},
		{uri: "/pg/chat/completions?beta=true", want: "/v1/chat/completions?beta=true"},
		{uri: "/v1/chat/completions?beta=true", want: "/v1/chat/completions?beta=true"},
	}
	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeRelayURI(tt.uri))
		})
	}
}

func TestPath2RelayMode(t *testing.T) {
	tests := []struct {
		path string
		want int
	}{
		{path: "/v1/alpha/search", want: RelayModeAlphaSearch},
		{path: "/v1/alpha/search?foo=1", want: RelayModeAlphaSearch},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, Path2RelayMode(tt.path))
		})
	}
}
