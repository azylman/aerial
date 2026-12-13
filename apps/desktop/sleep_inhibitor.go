package main

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/samber/oops"
)

// SleepInhibitor manages an OS power assertion that prevents idle system sleep.
type SleepInhibitor interface {
	SetActive(active bool) error
	Close() error
}

type sleepProcess interface {
	Wait() error
	Stop() error
}

type sleepProcessStarter func(name string, args ...string) (sleepProcess, error)

type execSleepProcess struct {
	cmd *exec.Cmd
}

func (p *execSleepProcess) Wait() error {
	return p.cmd.Wait()
}

func (p *execSleepProcess) Stop() error {
	if p.cmd.Process == nil {
		return nil
	}
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
		if killErr := p.cmd.Process.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			return oops.In(errDomain).Wrapf(killErr, "terminate sleep inhibitor process")
		}
	}
	return nil
}

func defaultSleepProcessStarter(name string, args ...string) (sleepProcess, error) {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return nil, oops.In(errDomain).With("command", name).Wrapf(err, "start sleep inhibitor process")
	}
	return &execSleepProcess{cmd: cmd}, nil
}

type runningSleepProcess struct {
	proc sleepProcess
	done chan struct{}
}

// CaffeinateInhibitor manages a macOS `caffeinate -s -w <pid>` child process.
type CaffeinateInhibitor struct {
	mu      sync.Mutex
	starter sleepProcessStarter
	binary  string
	pid     int
	active  *runningSleepProcess
	closed  bool
}

// NewCaffeinateInhibitor creates a SleepInhibitor backed by `caffeinate -s -w <pid>`.
func NewCaffeinateInhibitor(pid int) *CaffeinateInhibitor {
	return newCaffeinateInhibitorWithStarter(pid, defaultSleepProcessStarter)
}

func newCaffeinateInhibitorWithStarter(pid int, starter sleepProcessStarter) *CaffeinateInhibitor {
	if pid <= 0 {
		pid = os.Getpid()
	}
	if starter == nil {
		starter = defaultSleepProcessStarter
	}
	return &CaffeinateInhibitor{
		starter: starter,
		binary:  "caffeinate",
		pid:     pid,
	}
}

// SetActive starts or stops the sleep inhibitor process idempotently.
func (c *CaffeinateInhibitor) SetActive(active bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		if !active {
			return nil
		}
		return oops.In(errDomain).New("sleep inhibitor is closed")
	}

	if !active {
		return c.stopLocked()
	}

	if c.active != nil {
		select {
		case <-c.active.done:
			// Previous child exited unexpectedly; clear and restart below.
			c.active = nil
		default:
			return nil
		}
	}

	proc, err := c.starter(c.binary, "-s", "-w", strconv.Itoa(c.pid))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "start caffeinate")
	}
	done := make(chan struct{})
	go func() {
		_ = proc.Wait()
		close(done)
	}()
	c.active = &runningSleepProcess{proc: proc, done: done}
	return nil
}

// Close stops any active sleep inhibitor process and prevents future activation.
func (c *CaffeinateInhibitor) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.closed = true
	return c.stopLocked()
}

func (c *CaffeinateInhibitor) stopLocked() error {
	if c.active == nil {
		return nil
	}
	cur := c.active
	c.active = nil

	stopErr := cur.proc.Stop()
	<-cur.done
	if stopErr != nil {
		return oops.In(errDomain).Wrapf(stopErr, "stop caffeinate")
	}
	return nil
}

// parseHasInternalBattery returns true when `ioreg -c AppleSmartBattery -r`
// output reports `"BatteryInstalled" = Yes`.
func parseHasInternalBattery(ioregOutput string) bool {
	for _, line := range strings.Split(ioregOutput, "\n") {
		if !strings.Contains(line, `"BatteryInstalled"`) {
			continue
		}
		_, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(val), "Yes") {
			return true
		}
	}
	return false
}

// defaultKeepAwakeOnPower returns true for desktop Macs (no internal battery)
// and false for MacBooks.
func defaultKeepAwakeOnPower(hasBattery bool) bool {
	return !hasBattery
}
