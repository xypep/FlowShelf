package templates

import "strconv"

// SmartImportPath is the "Smart import" tab of the new-entry page: the
// entry form next to a pasted text.
const SmartImportPath = "/entries/new/smart"

// SmartPanel is the source side of the smart import page.
type SmartPanel struct {
	// Text is the pasted text.
	Text string
	// Segments are Text cut where suggestions were taken from; empty
	// until the server has read the text.
	Segments []SmartSegment
	// Targets are the fields a selection can go to.
	Targets []SmartTarget
	// Found is the number of fields the suggestions filled in.
	Found int
	// Read is set once the server has read the text.
	Read bool
	// Error is a problem with the text itself, such as its length.
	Error string
}

// SmartSegment is a piece of the pasted text. Field is the label of the
// field it went to, "" for text no field took.
type SmartSegment struct {
	Text  string
	Field string
}

// SmartTarget is a field a selection can be sent to: the element id of
// its control and its label.
type SmartTarget struct {
	ID    string
	Label string
}

// Outcome says what reading the text did.
func (s SmartPanel) Outcome() string {
	switch s.Found {
	case 0:
		return "No fields recognised. The text is in the description; select parts of it to fill in fields."
	case 1:
		return "1 field filled in. Check it before you save."
	}
	return strconv.Itoa(s.Found) + " fields filled in. Check them before you save."
}
