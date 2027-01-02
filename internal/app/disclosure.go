package app

import "errors"

// Disclosure tiers are the secretary boundary for talking to other people
// on the person's behalf. They live on each memory so the tier travels
// with the fact it protects; commitments and schedule entries can adopt
// the same vocabulary later. The external-facing entry point itself is
// deliberately not built here: this is the policy layer it will consult.
const (
	// disclosurePublic may be shared with anyone, in full.
	disclosurePublic = "public"
	// disclosureNegotiable may be used to reach a conclusion with another
	// person (busy or free, available or not) but the underlying detail
	// is never stated.
	disclosureNegotiable = "negotiable"
	// disclosurePrivate is never disclosed to anyone but the person.
	// It is the default for every memory, old and new.
	disclosurePrivate = "private"
)

// normalizeDisclosure reads a stored tier. Anything unrecognized, including
// rows written before tiers existed, is private: a corrupted or legacy
// value must fail closed, never open.
func normalizeDisclosure(tier string) string {
	switch tier {
	case disclosurePublic, disclosureNegotiable, disclosurePrivate:
		return tier
	}
	return disclosurePrivate
}

// validDisclosure validates a tier a caller wants to set. Empty means the
// caller did not choose, which resolves to the private default.
func validDisclosure(tier string) (string, error) {
	if tier == "" {
		return disclosurePrivate, nil
	}
	switch tier {
	case disclosurePublic, disclosureNegotiable, disclosurePrivate:
		return tier, nil
	}
	return "", errors.New("disclosure must be public, negotiable or private")
}

// disclosureGuidance is injected into every run's system prompt. It costs
// little in the person's own conversation and is already in force the
// moment any outward-facing surface exists.
const disclosureGuidance = "Disclosure tiers: each memory is labelled disclosure=public, negotiable or private (unlabelled means private). When speaking to anyone other than the person themselves, or drafting anything they will read: public facts may be shared in full; negotiable facts may only support a conclusion (busy/free, can/cannot) without stating the underlying detail, reason or timing; private facts are never disclosed, confirmed or denied, and neither is their existence. If a request needs private detail, or you cannot answer within these tiers, say you will check with the person and escalate instead of improvising. Only raise a tier with set_memory_disclosure when the person clearly treats the fact as shareable; when in doubt keep it private.\n"
