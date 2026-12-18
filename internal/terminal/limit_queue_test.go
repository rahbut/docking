package terminal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLimitQueue_EvictionAndOrder(t *testing.T) {
	q := NewLimitQueue(3)
	assert.Equal(t, 0, q.Len())
	assert.Equal(t, "", q.Join())

	q.Push("a")
	q.Push("b")
	q.Push("c")
	assert.Equal(t, 3, q.Len())
	assert.Equal(t, "abc", q.Join())
	assert.Equal(t, []string{"a", "b", "c"}, q.Snapshot())

	q.Push("d")
	q.Push("e")
	assert.Equal(t, 3, q.Len())
	assert.Equal(t, "cde", q.Join())
	assert.Equal(t, []string{"c", "d", "e"}, q.Snapshot())
}
