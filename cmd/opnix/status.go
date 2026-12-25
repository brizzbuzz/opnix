package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/brizzbuzz/opnix/internal/status"
)

type statusCommand struct {
	fs          *flag.FlagSet
	dir, format string
	maxAge      time.Duration
	now         func() time.Time
}

func newStatusCommand() *statusCommand {
	c := &statusCommand{fs: commandFlags("status", "status --status-dir DIR [options]"), now: time.Now}
	c.fs.StringVar(&c.dir, "status-dir", "", "Private directory used by the refresh")
	c.fs.StringVar(&c.format, "format", "human", "Output format: human or json")
	c.fs.DurationVar(&c.maxAge, "max-age", 0, "Compare last success age to a duration such as 24h")
	return c
}

func (c *statusCommand) Name() string { return c.fs.Name() }
func (c *statusCommand) Init(args []string) error {
	if err := c.fs.Parse(args); err != nil {
		return err
	}
	if c.dir == "" || c.fs.NArg() != 0 {
		return fmt.Errorf("provide one --status-dir and no positional arguments")
	}
	if c.format != "human" && c.format != "json" {
		return fmt.Errorf("use --format human or json")
	}
	if c.maxAge < 0 {
		return fmt.Errorf("--max-age cannot be negative")
	}
	return nil
}

func (c *statusCommand) Run() error {
	record, err := status.Read(c.dir)
	if err != nil {
		return fmt.Errorf("cannot read private status; check ownership, permissions and record integrity")
	}
	var stale *bool
	if c.maxAge > 0 && record.LastSuccess != nil {
		age := c.now().Sub(*record.LastSuccess)
		if age >= 0 {
			value := age > c.maxAge
			stale = &value
		}
	}
	if c.format == "json" {
		return json.NewEncoder(os.Stdout).Encode(struct {
			status.Record
			Stale *bool `json:"stale"`
		}{record, stale})
	}
	_, err = fmt.Fprintf(os.Stdout, "Last attempt: %s\nLast success: %s\nOutcome: %s\nPending actions: %s\nStale: %s\n",
		statusTime(record.LastAttempt), statusTime(record.LastSuccess), record.Outcome, statusValue(record.Pending), statusValue(stale))
	return err
}

func statusTime(v *time.Time) string {
	if v == nil {
		return "unknown"
	}
	return v.UTC().Format(time.RFC3339Nano)
}

func statusValue[T int | bool](v *T) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprint(*v)
}
