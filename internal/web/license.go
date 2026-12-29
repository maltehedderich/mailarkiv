package web

// LicenseState is where a license stands today.
type LicenseState string

const (
	LicenseNone     LicenseState = "none"
	LicenseRejected LicenseState = "rejected"
	LicenseValid    LicenseState = "valid"
	LicenseExpiring LicenseState = "expiring"
	LicenseExpired  LicenseState = "expired"
)

// LicenseStatus is what the status screen shows about the license.
type LicenseStatus struct {
	State LicenseState
	// Expires is the last day the license is valid, such as 2027-12-31, in
	// UTC. Empty for LicenseNone and LicenseRejected.
	Expires string
	// DaysLeft counts from today to Expires. Only LicenseExpiring sets it.
	DaysLeft int
}

// isProblem reports whether the license needs someone to act. A server without
// a license file may run that way on purpose.
func (l LicenseStatus) isProblem() bool {
	switch l.State {
	case LicenseExpiring, LicenseExpired, LicenseRejected:
		return true
	default:
		return false
	}
}

type licenseJSON struct {
	State   LicenseState `json:"state"`
	Expires string       `json:"expires,omitempty"`
	// DaysLeft is a pointer, because 0 means that today is the last day.
	DaysLeft *int `json:"days_left,omitempty"`
}

// licenseAnswer is nil in a program that needs no license.
func (s *server) licenseAnswer() *licenseJSON {
	if s.license == nil {
		return nil
	}
	status := s.license()
	answer := &licenseJSON{State: status.State, Expires: status.Expires}
	if status.State == LicenseExpiring {
		answer.DaysLeft = &status.DaysLeft
	}
	return answer
}
