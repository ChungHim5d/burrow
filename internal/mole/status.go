package mole

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Status is one sample from mo status --watch --interval=2s.
type Status struct {
	CollectedAt    Opt[string]    `json:"collected_at"`
	Host           Opt[string]    `json:"host"`
	Uptime         Opt[string]    `json:"uptime"`
	HealthScore    Opt[float64]   `json:"health_score"`
	HealthScoreMsg Opt[string]    `json:"health_score_msg"`
	CPU            StatusCPU      `json:"cpu"`
	Memory         StatusMemory   `json:"memory"`
	Disks          Opt[[]Disk]    `json:"disks"`
	Network        Opt[[]Network] `json:"network"`
	// TopProcesses is null on the first sample of a watch run, so null means
	// Unknown (OK false), not an empty list.
	TopProcesses Opt[[]TopProcess]      `json:"top_processes"`
	Batteries    Opt[[]json.RawMessage] `json:"batteries"`
}

// StatusCPU holds processor usage and core counts.
type StatusCPU struct {
	Usage     Opt[float64] `json:"usage"`
	CoreCount Opt[int]     `json:"core_count"`
	Logical   Opt[int]     `json:"logical_cpu"`
}

// StatusMemory holds memory figures in bytes.
type StatusMemory struct {
	Used        Opt[float64] `json:"used"`
	Total       Opt[float64] `json:"total"`
	UsedPercent Opt[float64] `json:"used_percent"`
}

// Disk is one mounted volume.
type Disk struct {
	Mount       Opt[string]  `json:"mount"`
	Device      Opt[string]  `json:"device"`
	Used        Opt[float64] `json:"used"`
	Total       Opt[float64] `json:"total"`
	UsedPercent Opt[float64] `json:"used_percent"`
	FSType      Opt[string]  `json:"fstype"`
	External    Opt[bool]    `json:"external"`
}

// Network is one interface with its current rates in MB/s.
type Network struct {
	Name      Opt[string]  `json:"name"`
	RxRateMBS Opt[float64] `json:"rx_rate_mbs"`
	TxRateMBS Opt[float64] `json:"tx_rate_mbs"`
	IP        Opt[string]  `json:"ip"`
}

// TopProcess is one entry from the busiest-process list.
type TopProcess struct {
	Name        Opt[string]  `json:"name"`
	PID         Opt[int]     `json:"pid"`
	CPU         Opt[float64] `json:"cpu"`
	MemoryBytes Opt[int64]   `json:"memory_bytes"`
}

type statusWire struct {
	CollectedAt    Opt[string]            `json:"collected_at"`
	Host           Opt[string]            `json:"host"`
	Uptime         Opt[string]            `json:"uptime"`
	HealthScore    Opt[float64]           `json:"health_score"`
	HealthScoreMsg Opt[string]            `json:"health_score_msg"`
	CPU            json.RawMessage        `json:"cpu"`
	Memory         json.RawMessage        `json:"memory"`
	Disks          Opt[[]Disk]            `json:"disks"`
	Network        Opt[[]Network]         `json:"network"`
	TopProcesses   Opt[[]TopProcess]      `json:"top_processes"`
	Batteries      Opt[[]json.RawMessage] `json:"batteries"`
}

// ParseStatusLine parses one JSON object line from mo status.
func ParseStatusLine(line []byte) (Status, error) {
	const cmd = "status"
	var w statusWire
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return Status{}, parseErr(cmd, "empty line")
	}
	if trimmed[0] != '{' {
		return Status{}, parseErr(cmd, "expected a JSON object, got %q", preview(trimmed))
	}
	if err := json.Unmarshal(trimmed, &w); err != nil {
		return Status{}, parseErr(cmd, "invalid JSON: %v", err)
	}
	if err := require(w.HealthScore, cmd, "health_score"); err != nil {
		return Status{}, err
	}
	if err := requireObject(w.CPU, cmd, "cpu"); err != nil {
		return Status{}, err
	}
	if err := requireObject(w.Memory, cmd, "memory"); err != nil {
		return Status{}, err
	}
	var cpu StatusCPU
	if err := json.Unmarshal(w.CPU, &cpu); err != nil {
		return Status{}, parseErr(cmd, "field \"cpu\": %v", err)
	}
	var mem StatusMemory
	if err := json.Unmarshal(w.Memory, &mem); err != nil {
		return Status{}, parseErr(cmd, "field \"memory\": %v", err)
	}
	st := Status{
		CollectedAt:    w.CollectedAt,
		Host:           w.Host,
		Uptime:         w.Uptime,
		HealthScore:    w.HealthScore,
		HealthScoreMsg: w.HealthScoreMsg,
		CPU:            cpu,
		Memory:         mem,
		Disks:          w.Disks,
		Network:        w.Network,
		TopProcesses:   w.TopProcesses,
		Batteries:      w.Batteries,
	}
	if st.Disks.OK {
		for i, d := range st.Disks.Value {
			if err := requireObjectField(cmd, fmt.Sprintf("disks[%d]", i), d.Mount); err != nil {
				return Status{}, err
			}
		}
	}
	if st.Network.OK {
		for i := range st.Network.Value {
			n := &st.Network.Value[i]
			// A null name is tolerated as Unknown, but must not crash.
			if n.Name.OK && n.Name.Value == "" {
				n.Name.OK = false
			}
		}
	}
	if st.TopProcesses.OK {
		for i := range st.TopProcesses.Value {
			p := &st.TopProcesses.Value[i]
			if !p.Name.OK || p.Name.Value == "" {
				p.Name = Opt[string]{Value: Unknown, OK: true}
			}
		}
	}
	return st, nil
}

func requireObjectField(command, field string, mount Opt[string]) error {
	if !mount.OK || mount.Value == "" {
		return parseErr(command, "missing or empty field %q", field+".mount")
	}
	return nil
}

// StatusEvent carries one parsed sample or a stream error.
type StatusEvent struct {
	Status Status
	Err    error
}

// Status runs mo status --watch --interval=<interval> and streams parsed
// samples. The stream stops when ctx is cancelled, when mo exits, or when no
// line arrives within the idle timeout. Cancelling stops the mo process tree.
func (c *Client) Status(ctx context.Context, interval time.Duration) <-chan StatusEvent {
	if interval <= 0 {
		interval = c.StatusInterval
	}
	if interval <= 0 {
		interval = DefaultStatusInterval
	}
	idle := c.StatusIdleTimeout
	if idle <= 0 {
		idle = 3 * interval
		if idle < DefaultStatusIdle {
			idle = DefaultStatusIdle
		}
	}
	out := make(chan StatusEvent, 8)
	go func() {
		defer close(out)
		c.runStatus(ctx, interval, idle, out)
	}()
	return out
}

func (c *Client) runStatus(ctx context.Context, interval, idle time.Duration, out chan<- StatusEvent) {
	path, err := c.resolve()
	if err != nil {
		sendEvent(ctx, out, StatusEvent{Err: err})
		return
	}
	// Status has no fixed overall timeout; idle and cancellation stop it.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := c.newCommand(runCtx, path, nil, "status", "--watch", "--interval="+intervalArg(interval))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		sendEvent(ctx, out, StatusEvent{Err: parseErr("status", "cannot read output: %v", err)})
		return
	}
	if err := cmd.Start(); err != nil {
		sendEvent(ctx, out, StatusEvent{Err: fmt.Errorf("%w: %v", ErrNotInstalled, err)})
		return
	}
	c.track(cmd.Process)
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		c.untrack(cmd.Process)
		done <- err
	}()

	lines := make(chan []byte, 4)
	readErr := make(chan error, 1)
	go readLines(stdout, lines, readErr)

	timer := time.NewTimer(idle)
	defer timer.Stop()
	stopProc := func() {
		cancel()
		killTree(cmd.Process)
		<-done
	}
	handleLine := func(line []byte) bool {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(idle)
		if len(bytes.TrimSpace(line)) == 0 {
			return true
		}
		st, err := ParseStatusLine(line)
		if err != nil {
			return sendEvent(ctx, out, StatusEvent{Err: err})
		}
		return sendEvent(ctx, out, StatusEvent{Status: st})
	}
	for {
		select {
		case <-ctx.Done():
			stopProc()
			return
		case <-timer.C:
			stopProc()
			sendEvent(ctx, out, StatusEvent{Err: &timeoutError{command: "status", limit: idle}})
			return
		case line, open := <-lines:
			if !open {
				rerr := <-readErr
				if ctx.Err() != nil {
					stopProc()
					return
				}
				if rerr != nil && !errors.Is(rerr, io.EOF) {
					sendEvent(ctx, out, StatusEvent{Err: fmt.Errorf("mole: status: %w", rerr)})
					<-done
					return
				}
				if werr := <-done; werr != nil {
					sendEvent(ctx, out, StatusEvent{Err: fmt.Errorf("mole: status: %w", werr)})
				}
				return
			}
			if !handleLine(line) {
				stopProc()
				return
			}
		}
	}
}

// readLines forwards newline-terminated lines from r.
func readLines(r io.Reader, lines chan<- []byte, errc chan<- error) {
	defer close(lines)
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			lines <- line
		}
		if err != nil {
			errc <- err
			return
		}
	}
}

// sendEvent delivers ev unless the caller has gone away.
func sendEvent(ctx context.Context, out chan<- StatusEvent, ev StatusEvent) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

func intervalArg(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", int(d/time.Second))
	}
	return d.String()
}
