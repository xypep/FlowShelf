package templates

import "strconv"

// GeneralSettings is the data of the settings overview: how the instance
// is set up. What comes from the config file is shown, not edited.
type GeneralSettings struct {
	// Public says visitors without an account may see public entries.
	Public bool
	// Registration is the mode from the config file.
	Registration string
	// Pending counts the accounts that wait for approval.
	Pending int
	// UploadLimit is the size limit per file from the config file.
	UploadLimit int64
	// UploadTypes is the instance-wide list of allowed file types, ""
	// when every type may be uploaded.
	UploadTypes string
}

// AccessName names the access mode.
func (g GeneralSettings) AccessName() string {
	if g.Public {
		return "Public"
	}
	return "Private"
}

// AccessSummary says who gets to see entries.
func (g GeneralSettings) AccessSummary() string {
	if g.Public {
		return "Anyone can browse and download public entries. Uploading still needs an account."
	}
	return "Only signed-in members can see entries. Visitors are asked to sign in."
}

// RegistrationName names the registration mode.
func (g GeneralSettings) RegistrationName() string {
	switch g.Registration {
	case "invite":
		return "Invite link"
	case "approval":
		return "Admin approval"
	case "invite+approval":
		return "Invite link and admin approval"
	default:
		return "Closed"
	}
}

// PendingText says how many accounts wait for approval.
func (g GeneralSettings) PendingText() string {
	switch g.Pending {
	case 0:
		return "Nobody is waiting"
	case 1:
		return "1 account is waiting"
	default:
		return strconv.Itoa(g.Pending) + " accounts are waiting"
	}
}

// TypesText names the file types that may be uploaded.
func (g GeneralSettings) TypesText() string {
	if g.UploadTypes == "" {
		return "Every type"
	}
	return g.UploadTypes
}
