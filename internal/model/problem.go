package model

import "fmt"

// Class is why something did not work. Its number is gru's exit code.
type Class int

const (
	Failed Class = iota + 1
	Usage
	NotFound
	Network
	Refused
	BlockedByGate
)

// Problem is gru's one error type: what is wrong, and the fix where there is one.
type Problem struct {
	Class   Class  `json:"class"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

func (p *Problem) Error() string {
	if p.Fix == "" {
		return p.Message
	}
	return p.Message + ". " + p.Fix
}

func Problemf(class Class, format string, args ...any) *Problem {
	return &Problem{Class: class, Message: fmt.Sprintf(format, args...)}
}

func (p *Problem) WithFix(format string, args ...any) *Problem {
	p.Fix = fmt.Sprintf(format, args...)
	return p
}
