package advisory

import "testing"

func TestLockSpacesAreDistinct(t *testing.T) {
	spaces := map[int32]bool{}
	for _, space := range []int32{ReplicaAccount, JobAccount, TokenAccount} {
		if spaces[space] {
			t.Errorf("lock space %d is used twice", space)
		}
		spaces[space] = true
	}
}
