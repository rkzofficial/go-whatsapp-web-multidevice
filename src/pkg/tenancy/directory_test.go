package tenancy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExclusiveOwnership(t *testing.T) {
	a := Tenant{ID: "one", Subject: "alice", Slots: []string{"home", "other"}}
	b := Tenant{ID: "two", Subject: "bob", Slots: []string{"work"}}
	d, err := New([]Tenant{a, b})
	require.NoError(t, err)
	a.Slots[0] = "work"
	require.True(t, d.Owns("alice", "home"))
	require.True(t, d.Owns("alice", "other"))
	require.True(t, d.Owns("bob", "work"))
	require.False(t, d.Owns("alice", "work"))
	require.False(t, d.Owns("bob", "home"))
	require.False(t, d.Owns("unknown", "unknown"))
	require.False(t, d.Owns("bob", "WORK"))
	require.False(t, (*Directory)(nil).Owns("bob", "work"))
	for _, bad := range []Tenant{
		{}, {ID: "two", Subject: "eve"}, {ID: "three", Subject: "bob"},
		{ID: "three", Subject: "eve", Slots: []string{"work"}},
		{ID: "three", Subject: "eve", Slots: []string{" work"}},
		{ID: "three", Subject: "eve", Slots: []string{""}},
	} {
		_, err = New([]Tenant{b, bad})
		require.Error(t, err)
	}
}
