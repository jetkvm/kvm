package types

import (
	"testing"

	"github.com/guregu/null/v6"
	"github.com/stretchr/testify/assert"
)

func TestNetworkConfigRedacted(t *testing.T) {
	tests := []struct {
		proxy string
		want  string
	}{
		{"", ""},
		{"http://proxy:3128", "http://proxy:3128"},
		{"proxy:3128", "proxy:3128"},
		{"http://user:pass@proxy:3128", "http://user:xxxxx@proxy:3128"},
		// does not parse: invalid port
		{"http://user:pass@proxy:bad", "[redacted]"},
		// parses without a user: "user" is taken as the scheme
		{"user:pass@proxy:3128", "[redacted]"},
		// an unescaped "/", "?" or "#" in the password ends the host early
		{"http://user:p@ss/word@proxy:3128", "[redacted]"},
		{"http://user:p?ss@proxy:3128", "[redacted]"},
		{"http://user:p#ss@proxy:3128", "[redacted]"},
		// an "@" in the password is fine: the user info ends at the last one
		{"http://user:p@ss@proxy:3128", "http://user:xxxxx@proxy:3128"},
	}
	for _, tt := range tests {
		c := &NetworkConfig{HTTPProxy: null.StringFrom(tt.proxy)}
		got := c.Redacted()
		assert.Equal(t, tt.want, got.HTTPProxy.String, tt.proxy)
		assert.Equal(t, tt.proxy, c.HTTPProxy.String, "original changed for %q", tt.proxy)
		if tt.want == tt.proxy {
			assert.Same(t, c, got, "copied without need for %q", tt.proxy)
		}
	}

	var nilConfig *NetworkConfig
	assert.Nil(t, nilConfig.Redacted())
}
