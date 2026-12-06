package outcome

import "time"

type Class uint8

const (
	Unknown Class = iota
	NotStarted
	RateLimited
	Rejected
	Unauthorized
)

func Classify(err error, class Class) error { return err }

func RateLimitedAfter(err error, after time.Duration) error { return err }

func ClassOf(err error) Class { return Unknown }

func FromHTTPStatus(status int) Class { return Unknown }
