package spec

import "fmt"

// Website logs (access, error, WAF) rotate daily; this is how many days are kept.
const ActionLogRetention = "server.log_retention"

const (
	MinLogDays     = 7
	MaxLogDays     = 366
	DefaultLogDays = 31
)

type LogRetention struct {
	Days int `json:"days"`
}

func (l LogRetention) Validate() error {
	if l.Days < MinLogDays || l.Days > MaxLogDays {
		return fmt.Errorf("log retention must be %d-%d days", MinLogDays, MaxLogDays)
	}
	return nil
}
