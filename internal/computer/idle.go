package computer

import "time"

// Idle reclamation happens in layers, and the layers must not share a
// threshold: if the guest desktop and the whole computer reclaim at the
// same idle mark, a resume pays both cold starts at once.
//
// Layer 1 (this repo, guest): the desktop process stops first. The VM keeps
// running, so browser tabs, logins and shell state survive.
// Layer 2 (host manager, outside this repo): the VM hibernates to a disk
// snapshot. Its threshold is reported to us as Info.DesktopIdleSeconds and
// must stay above layer 1; the manager owns the value, this constant only
// documents the contract so a same-value report is recognisable as a bug.
// Layer 2 on E2B (this repo): the sandbox auto-pauses. E2B has no separate
// desktop layer worth staggering against, but the pause still sits above
// the guest desktop timeout so the desktop stops before the sandbox does.
const (
	GuestDesktopIdleTimeout = 10 * time.Minute
	E2BIdleTimeout          = 15 * time.Minute
	// VMHibernateIdleFloor is the minimum idle window the host manager
	// should use before hibernating the VM, so it never fires together
	// with the guest desktop timeout.
	VMHibernateIdleFloor = 30 * time.Minute
)
