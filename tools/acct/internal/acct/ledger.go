package acct

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"time"
)

// Launch is one line of ledger.jsonl: which account a CLI started as, where
// and why. Usage attribution and pool load both read it.
type LaunchRecord struct {
	TS       string `json:"ts"`
	PID      int    `json:"pid"`
	Start    uint64 `json:"start,omitempty"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Source   string `json:"source"`
	Pool     string `json:"pool,omitempty"`
	Job      string `json:"job,omitempty"`
	Dir      string `json:"dir"`
	// Terminal is the herdr terminal or pane the launch ran in, if any, so
	// UIs can show each pane's account.
	Terminal string `json:"terminal,omitempty"`
}

// TerminalID names the terminal multiplexer pane this process runs in.
func TerminalID() string {
	if t := os.Getenv("HC_TERMINAL_ID"); t != "" { // herdr-app / herdr-core
		return t
	}
	if p := os.Getenv("HERDR_PANE_ID"); p != "" { // herdr TUI
		return "pane:" + p
	}
	return ""
}

func (r LaunchRecord) Time() time.Time {
	t, _ := time.Parse(time.RFC3339Nano, r.TS)
	return t
}

func appendLedger(r LaunchRecord) error {
	if err := os.MkdirAll(DataDir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(LedgerPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(r)
	_, err = f.Write(append(b, '\n'))
	return err
}

// ReadLedger returns launches, oldest first. tail > 0 reads only about that
// many bytes from the end (enough for live-load checks).
func ReadLedger(tail int64) ([]LaunchRecord, error) {
	f, err := os.Open(LedgerPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	skipFirst := false
	if tail > 0 {
		if fi, err := f.Stat(); err == nil && fi.Size() > tail {
			f.Seek(fi.Size()-tail, io.SeekStart)
			skipFirst = true
		}
	}
	var out []LaunchRecord
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if skipFirst {
			skipFirst = false
			continue
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec LaunchRecord
		if json.Unmarshal(line, &rec) == nil {
			out = append(out, rec)
		}
	}
	return out, sc.Err()
}

// LiveLaunches are ledger launches whose process is still running, newest
// record per pid.
func LiveLaunches() []LaunchRecord {
	recs, _ := ReadLedger(4 << 20)
	byPID := map[int]LaunchRecord{}
	for _, r := range recs {
		byPID[r.PID] = r
	}
	var out []LaunchRecord
	for _, r := range byPID {
		if SameProcess(r.PID, r.Start) {
			out = append(out, r)
		}
	}
	return out
}
