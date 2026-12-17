package usage

import (
	"bufio"
	"bytes"
	"encoding/gob"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"example.org/herdr/acct/internal/acct"
)

// Rec is one billed model call: tokens a reply used.
type Rec struct {
	ID    string // dedupe key (Claude copies earlier messages into resumed sessions)
	TS    int64  // unix seconds
	Model string
	In    int64 // input tokens not read from cache
	Out   int64
	CR    int64 // cache read
	CW    int64 // cache write
}

// fileScan is what's been read from one session log so far. Logs are
// append-only, so the next scan continues from Offset.
type fileScan struct {
	Provider string
	Size     int64
	Mod      int64
	Offset   int64
	Session  string
	Cwd      string
	Recs     []Rec
	// Codex reports cumulative totals; we keep the last to take deltas.
	CodexPrev  [3]int64 // input(non-cached), cached, output
	CodexModel string
	Limits     *Limits // latest rate_limits in a Codex log
	LimitsTS   int64
}

type scanCache struct {
	Version int
	Files   map[string]*fileScan
}

const cacheVersion = 2

func cachePath() string { return filepath.Join(acct.UsageDir(), "scan.gob") }

func loadCache() *scanCache {
	c := &scanCache{}
	if f, err := os.Open(cachePath()); err == nil {
		gob.NewDecoder(f).Decode(c)
		f.Close()
	}
	if c.Version != cacheVersion || c.Files == nil {
		c = &scanCache{Version: cacheVersion, Files: map[string]*fileScan{}}
	}
	return c
}

func (c *scanCache) save() error {
	os.MkdirAll(acct.UsageDir(), 0o700)
	tmp := cachePath() + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(c); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(tmp, cachePath())
}

// logRoots lists the folders holding each provider's session logs, across
// every account home (shared ones resolve to the same folder once).
func logRoots() map[string][]string {
	cfg, _ := acct.LoadConfig()
	st, err := acct.LoadState()
	if err != nil {
		st = &acct.State{}
	}
	ps := acct.Providers(cfg)
	out := map[string][]string{}
	seen := map[string]bool{}
	add := func(prov, dir string) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || seen[real] {
			return
		}
		seen[real] = true
		out[prov] = append(out[prov], real)
	}
	for _, prov := range []string{"claude", "codex"} {
		p := ps[prov]
		for _, a := range st.AccountsOf(prov) {
			home := a.HomeDir(p)
			if prov == "claude" {
				add(prov, filepath.Join(home, "projects"))
			} else {
				add(prov, filepath.Join(home, "sessions"))
				add(prov, filepath.Join(home, "archived_sessions"))
			}
		}
	}
	return out
}

// Scan brings the cache up to date with every session log and returns it.
// onlySince > 0 skips files not modified since then (fast limit checks).
func Scan(onlySince time.Time) (*scanCache, error) {
	c := loadCache()
	type job struct {
		path string
		fs   *fileScan
		size int64
		mod  int64
	}
	var jobs []job
	present := map[string]bool{}
	for prov, roots := range logRoots() {
		for _, root := range roots {
			filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				present[path] = true
				if !onlySince.IsZero() && info.ModTime().Before(onlySince) {
					return nil
				}
				f := c.Files[path]
				if f != nil && f.Size == info.Size() && f.Mod == info.ModTime().UnixNano() {
					return nil
				}
				if f == nil || info.Size() < f.Size || f.Provider != prov {
					f = &fileScan{Provider: prov}
				}
				jobs = append(jobs, job{path, f, info.Size(), info.ModTime().UnixNano()})
				return nil
			})
		}
	}
	if onlySince.IsZero() {
		for p := range c.Files {
			if !present[p] {
				delete(c.Files, p)
			}
		}
	}
	if len(jobs) == 0 {
		return c, nil
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ch := make(chan job)
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				if err := readLog(j.path, j.fs); err != nil {
					continue
				}
				j.fs.Size, j.fs.Mod = j.size, j.mod
				mu.Lock()
				c.Files[j.path] = j.fs
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	wg.Wait()
	return c, c.save()
}

// readLog reads complete lines from f.Offset on.
func readLog(path string, f *fileScan) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	if _, err := fh.Seek(f.Offset, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(fh, 256*1024)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			f.Offset += int64(len(line))
			if f.Provider == "claude" {
				claudeLine(f, line)
			} else {
				codexLine(f, line)
			}
		}
		if err != nil {
			return nil // EOF or a partial last line: the next scan picks it up
		}
	}
}

var (
	kUsage      = []byte(`"usage"`)
	kAssistant  = []byte(`"assistant"`)
	kSessionID  = []byte(`"sessionId"`)
	kTokenCount = []byte(`"token_count"`)
	kMeta       = []byte(`"session_meta"`)
	kTurn       = []byte(`"turn_context"`)
)

func claudeLine(f *fileScan, line []byte) {
	if f.Session == "" && bytes.Contains(line, kSessionID) {
		var h struct {
			S   string `json:"sessionId"`
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(line, &h) == nil {
			f.Session, f.Cwd = h.S, h.Cwd
		}
	}
	if !bytes.Contains(line, kUsage) || !bytes.Contains(line, kAssistant) {
		return
	}
	var m struct {
		Type string `json:"type"`
		TS   string `json:"timestamp"`
		Req  string `json:"requestId"`
		Cwd  string `json:"cwd"`
		Msg  struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage *struct {
				In  int64 `json:"input_tokens"`
				Out int64 `json:"output_tokens"`
				CR  int64 `json:"cache_read_input_tokens"`
				CW  int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &m) != nil || m.Type != "assistant" || m.Msg.Usage == nil || m.Msg.Model == "<synthetic>" {
		return
	}
	if f.Cwd == "" {
		f.Cwd = m.Cwd
	}
	t, _ := time.Parse(time.RFC3339Nano, m.TS)
	u := m.Msg.Usage
	f.Recs = append(f.Recs, Rec{ID: m.Msg.ID + ":" + m.Req, TS: t.Unix(), Model: m.Msg.Model, In: u.In, Out: u.Out, CR: u.CR, CW: u.CW})
}

type codexRL struct {
	Primary   *codexWin `json:"primary"`
	Secondary *codexWin `json:"secondary"`
	Plan      string    `json:"plan_type"`
}

type codexWin struct {
	Used    float64 `json:"used_percent"`
	Minutes int     `json:"window_minutes"`
	Resets  int64   `json:"resets_at"`
}

func codexLine(f *fileScan, line []byte) {
	switch {
	case bytes.Contains(line, kMeta) && f.Session == "":
		var m struct {
			P struct {
				ID  string `json:"id"`
				Cwd string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &m) == nil {
			f.Session, f.Cwd = m.P.ID, m.P.Cwd
		}
	case bytes.Contains(line, kTurn):
		var m struct {
			P struct {
				Model string `json:"model"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &m) == nil && m.P.Model != "" {
			f.CodexModel = m.P.Model
		}
	case bytes.Contains(line, kTokenCount):
		var m struct {
			TS string `json:"timestamp"`
			P  struct {
				Type string `json:"type"`
				Info *struct {
					Total struct {
						In     int64 `json:"input_tokens"`
						Cached int64 `json:"cached_input_tokens"`
						Out    int64 `json:"output_tokens"`
					} `json:"total_token_usage"`
				} `json:"info"`
				RL *codexRL `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &m) != nil || m.P.Type != "token_count" {
			return
		}
		t, _ := time.Parse(time.RFC3339Nano, m.TS)
		if m.P.Info != nil {
			tot := m.P.Info.Total
			cur := [3]int64{tot.In - tot.Cached, tot.Cached, tot.Out}
			d := [3]int64{}
			grew := false
			for i := range cur {
				d[i] = cur[i] - f.CodexPrev[i]
				if d[i] < 0 { // totals restarted
					d = cur
					grew = true
					break
				}
				if d[i] > 0 {
					grew = true
				}
			}
			if grew {
				f.Recs = append(f.Recs, Rec{TS: t.Unix(), Model: f.CodexModel, In: d[0], CR: d[1], Out: d[2]})
				f.CodexPrev = cur
			}
		}
		if rl := m.P.RL; rl != nil && t.Unix() >= f.LimitsTS {
			l := &Limits{UpdatedAt: t.UnixMilli(), Source: "codex-log", Plan: rl.Plan}
			for _, w := range []*codexWin{rl.Primary, rl.Secondary} {
				if w == nil || w.Resets == 0 {
					continue
				}
				win := &Window{UsedPct: w.Used, ResetsAt: w.Resets * 1000, Minutes: w.Minutes}
				if w.Minutes <= 600 {
					l.FiveHour = win
				} else {
					l.Week = win
				}
			}
			f.Limits, f.LimitsTS = l, t.Unix()
		}
	}
}
