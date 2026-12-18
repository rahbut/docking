package ratelimit

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"golang.org/x/time/rate"
)

func TestIPRateLimiter(t *testing.T) {
	lim := NewIPRateLimiter(rate.Every(time.Minute), 2)
	assert.True(t, lim.Allow("10.0.0.1"))
	assert.True(t, lim.Allow("10.0.0.1"))
	assert.False(t, lim.Allow("10.0.0.1"))
	// Independent IP still has full burst.
	assert.True(t, lim.Allow("10.0.0.2"))
}
