package wire

import "time"

// AgentSchedule lives on the home machine. Only the opaque token and NextAt
// go to the control plane. Temporary agent_wake timers use a separate slot.
type AgentSchedule struct {
	Kind string `json:"kind"`
	At   string `json:"at,omitempty"`
	Time string `json:"time,omitempty"`
	Zone string `json:"zone,omitempty"`
	Task string `json:"task,omitempty"`
}

type ScheduleState struct {
	Schedule *AgentSchedule `json:"schedule"`
	NextAt   *time.Time     `json:"nextAt,omitempty"`
	Revision string         `json:"revision"`
	WakeAt   *time.Time     `json:"wakeAt,omitempty"`
}
