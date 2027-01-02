package computer

import "testing"

// The reclamation layers must stay staggered: same-value thresholds fire
// together and a resume pays both cold starts at once.
func TestIdleThresholdsStaggered(t *testing.T) {
	if GuestDesktopIdleTimeout >= E2BIdleTimeout {
		t.Fatalf("guest desktop %v must reclaim before E2B pause %v", GuestDesktopIdleTimeout, E2BIdleTimeout)
	}
	if E2BIdleTimeout >= VMHibernateIdleFloor {
		t.Fatalf("E2B pause %v must sit below the VM hibernate floor %v", E2BIdleTimeout, VMHibernateIdleFloor)
	}
}
