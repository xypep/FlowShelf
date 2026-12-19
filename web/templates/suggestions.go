package templates

import (
	"strconv"
	"time"
)

// Addresses of the category suggestions.
const (
	SuggestionsPath     = "/suggestions"
	SuggestionNewPath   = "/suggestions/new"
	SuggestionsShow     = "show"
	SuggestionsDecided  = "decided"
	SuggestionParent    = "parent"
	SuggestionReasonMax = 500
	SuggestionReplyMax  = 1000
	SuggestionNoteMax   = 300
	// SuggestionReplyID is the reply field, where a refused reply returns to.
	SuggestionReplyID = "f-reply"
)

// SuggestionsDecidedURL is the list of what was accepted or declined.
func SuggestionsDecidedURL() string {
	return SuggestionsPath + "?" + SuggestionsShow + "=" + SuggestionsDecided
}

// SuggestionURL is the page of one suggestion with its discussion.
func SuggestionURL(id int64) string {
	return SuggestionsPath + "/" + strconv.FormatInt(id, 10)
}

// SuggestionActionURL is where a form of that page posts to: "replies",
// "accept", "decline" or "delete".
func SuggestionActionURL(id int64, action string) string {
	return SuggestionURL(id) + "/" + action
}

// SuggestionReplyDeleteURL removes one reply.
func SuggestionReplyDeleteURL(id, replyID int64) string {
	return SuggestionActionURL(id, "replies") + "/" + strconv.FormatInt(replyID, 10) + "/delete"
}

// SuggestionReplyPlace is a reply in its discussion.
func SuggestionReplyPlace(id, replyID int64) string {
	return SuggestionURL(id) + "#reply-" + strconv.FormatInt(replyID, 10)
}

// SuggestionNewURL is the form, with the place already chosen when the
// member comes from a category.
func SuggestionNewURL(parentID int64) string {
	if parentID == 0 {
		return SuggestionNewPath
	}
	return SuggestionNewPath + "?" + SuggestionParent + "=" + strconv.FormatInt(parentID, 10)
}

// SuggestionRow is one suggestion in the list.
type SuggestionRow struct {
	ID         int64
	Name       string
	Place      string // "Games / Minecraft", "" at the top level
	AuthorName string
	CreatedAt  int64
	Replies    int
	Status     string // "open", "accepted" or "declined"
	DecidedAt  int64
}

// URL is the page of the suggestion.
func (r SuggestionRow) URL() string { return SuggestionURL(r.ID) }

// Line says where the category would go and who asked for it.
func (r SuggestionRow) Line() string {
	return suggestionPlace(r.Place) + " · by " + r.AuthorName
}

// RepliesLabel counts the discussion: "No replies", "1 reply", "4 replies".
func (r SuggestionRow) RepliesLabel() string {
	if r.Replies == 0 {
		return "No replies"
	}
	return plural(r.Replies, "reply", "replies")
}

// At is when the row last moved: suggested, or decided.
func (r SuggestionRow) At() int64 {
	if r.DecidedAt != 0 {
		return r.DecidedAt
	}
	return r.CreatedAt
}

// When says how long ago that was.
func (r SuggestionRow) When() string { return RelativeTime(r.At(), time.Now()) }

// suggestionPlace words where a suggested category would go.
func suggestionPlace(path string) string {
	if path == "" {
		return "Top level"
	}
	return "In " + path
}

// suggestionStatus is the word and the badge of a decision.
func suggestionStatus(status string) (string, string) {
	switch status {
	case "accepted":
		return "Accepted", "badge badge-success"
	case "declined":
		return "Declined", "badge"
	}
	return "Open", "badge"
}

// StatusLabel words the status.
func (r SuggestionRow) StatusLabel() string {
	label, _ := suggestionStatus(r.Status)
	return label
}

// StatusClass is the badge of the status.
func (r SuggestionRow) StatusClass() string {
	_, class := suggestionStatus(r.Status)
	return class
}

// SuggestionsView is the list of suggestions: waiting or decided.
type SuggestionsView struct {
	Decided bool
	Rows    []SuggestionRow
}

// SuggestionForm is the form of a new suggestion, and the two fields an
// admin confirms when accepting one.
type SuggestionForm struct {
	ParentID int64 // 0 = top level
	Name     string
	Reason   string
	Places   []CategoryOption
	Errors   map[string]string
}

// SuggestionReply is one reply in the discussion.
type SuggestionReply struct {
	ID         int64
	AuthorName string
	// HasProfile is false once the account is gone.
	HasProfile bool
	Body       string
	CreatedAt  int64
	DeleteURL  string // "" for those who cannot remove replies
}

// Anchor is the element id of the reply.
func (r SuggestionReply) Anchor() string { return "reply-" + strconv.FormatInt(r.ID, 10) }

// When says how long ago the reply was written.
func (r SuggestionReply) When() string { return RelativeTime(r.CreatedAt, time.Now()) }

// SuggestionView is the page of one suggestion.
type SuggestionView struct {
	ID         int64
	Name       string
	Place      string
	Reason     string
	AuthorName string
	HasProfile bool
	CreatedAt  int64
	Status     string
	// CategoryURL leads to the category an accepted suggestion became.
	CategoryURL string
	DeciderName string
	DecidedAt   int64
	Note        string

	Replies    []SuggestionReply
	Reply      string // what was typed, after a refused reply
	ReplyError string

	// CanDecide shows the admin's forms; Accept carries name and place
	// as they would be created.
	CanDecide    bool
	Accept       SuggestionForm
	DeclineNote  string
	DeclineError string
}

// Open says that the suggestion still waits for a decision.
func (v SuggestionView) Open() bool { return v.Status == "open" }

// PlaceLabel words where the category would go.
func (v SuggestionView) PlaceLabel() string { return suggestionPlace(v.Place) }

// When says how long ago it was suggested.
func (v SuggestionView) When() string { return RelativeTime(v.CreatedAt, time.Now()) }

// StatusLabel words the status.
func (v SuggestionView) StatusLabel() string {
	label, _ := suggestionStatus(v.Status)
	return label
}

// StatusClass is the badge of the status.
func (v SuggestionView) StatusClass() string {
	_, class := suggestionStatus(v.Status)
	return class
}

// DecisionLine says who decided and when: "by root · Dec 17, 2026".
func (v SuggestionView) DecisionLine() string {
	line := FormatDate(v.DecidedAt)
	if v.DeciderName != "" {
		line = "by " + v.DeciderName + " · " + line
	}
	return line
}

// RepliesLabel counts the discussion for its heading.
func (v SuggestionView) RepliesLabel() string { return strconv.Itoa(len(v.Replies)) }

// suggestionsWaiting tells an admin how many suggestions want a decision.
func suggestionsWaiting(n int) string {
	if n == 1 {
		return "1 category suggestion waits for a decision."
	}
	return strconv.Itoa(n) + " category suggestions wait for a decision."
}
