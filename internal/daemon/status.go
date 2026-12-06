package daemon

import "time"

type StatusReport struct {
	PID        int             `json:"pid"`
	Version    int             `json:"version"`
	Socket     string          `json:"socket"`
	StartedAt  time.Time       `json:"startedAt"`
	PoolSize   int             `json:"poolSize"`
	Workers    []WorkerStatus  `json:"workers"`
	Sessions   []SessionStatus `json:"sessions"`
	QueueDepth int             `json:"queueDepth"`
}

type WorkerStatus struct {
	ID                 int    `json:"id"`
	PID                int    `json:"pid"`
	State              string `json:"state"`
	ConsecutiveCrashes int    `json:"consecutiveCrashes"`
	Restarts           int    `json:"restarts"`
	Session            string `json:"session,omitempty"`
}

type SessionStatus struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Lines int    `json:"lines"`
}

type StatusFile struct {
	PID       int       `json:"pid"`
	Socket    string    `json:"socket"`
	Version   int       `json:"version"`
	StartedAt time.Time `json:"startedAt"`
}
