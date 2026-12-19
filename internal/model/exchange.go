package model

import "time"

type State string

const (
	Blocked     State = "blocked"
	NotSent     State = "not sent"
	SentNoReply State = "sent, no reply"
	Completed   State = "completed"
)

type Check struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Found string `json:"found,omitempty"`
}

type Sent struct {
	Method   string   `json:"method"`
	URL      string   `json:"url"`
	Headers  []Header `json:"headers,omitempty"`
	Body     string   `json:"body,omitempty"`
	BodySize int      `json:"body_size"`
}

type Response struct {
	Status      int      `json:"status"`
	StatusText  string   `json:"status_text"`
	Headers     []Header `json:"headers,omitempty"`
	Size        int      `json:"size"`
	ContentType string   `json:"content_type"`
	BodyHash    string   `json:"body_hash"`
}

// Decision is the Gate's answer for one request. A block says which rule it was and what a human would
// have to change.
type Decision struct {
	Allowed bool   `json:"allowed"`
	Rule    string `json:"rule,omitempty"`
	Fix     string `json:"fix,omitempty"`
}

// Exchange is one request as sent and what came back. It is written once and never changed.
type Exchange struct {
	ID          int       `json:"id"`
	Run         int       `json:"run"`
	Time        time.Time `json:"time"`
	Path        string    `json:"path"`
	FileHash    string    `json:"file_hash,omitempty"`
	Environment string    `json:"environment"`
	State       State     `json:"state"`
	Sent        Sent      `json:"sent"`
	Response    Response  `json:"response"`
	Millis      int64     `json:"millis"`
	Checks      []Check   `json:"checks,omitempty"`
	Set         []string  `json:"variables_set,omitempty"`
	Unresolved  []string  `json:"unresolved,omitempty"`
	Gate        *Decision `json:"gate,omitempty"`
	Problem     *Problem  `json:"problem,omitempty"`
}

// Passed reports whether the exchange completed and every check held.
func (e Exchange) Passed() bool {
	if e.State != Completed {
		return false
	}
	for _, c := range e.Checks {
		if !c.OK {
			return false
		}
	}
	return true
}
