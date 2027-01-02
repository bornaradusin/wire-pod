// Package robotlog keeps the logs that WallyOS robots stream to wire-pod.
//
// A robot connects to TCP port 8085 and sends "#wally esn=XXXXXXXX" first, then its log lines
// prefixed with "<14>wally: ". Lines are stored in ./robot-logs/<esn>/<YYYY-MM-DD>.log, at most
// about 50 MB a day, and days older than a week are deleted.
package robotlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// Dir is where the logs are kept (a variable for the tests)
var Dir = "./robot-logs"

const (
	Port     = "8085"
	keepDays = 7
	maxDay   = 50 << 20
	maxLine  = 64 << 10
)

var (
	esnRe     = regexp.MustCompile(`^[0-9a-f]{8}$`)
	sourceRe  = regexp.MustCompile(`^[0-9a-z.-]{1,64}$`)
	dayRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	prefixRe  = regexp.MustCompile(`^<\d{1,3}>wally: `)
	writeMu   sync.Mutex
	startOnce sync.Once

	errBadName = errors.New("bad serial or day")
)

// Start registers the HTTP endpoints and starts the listener and the daily clean-up.
func Start() {
	startOnce.Do(func() {
		http.HandleFunc("/api-robotlog/", apiHandler)
		go listen()
		go cleanLoop()
	})
}

func listen() {
	ln, err := net.Listen("tcp", ":"+Port)
	if err != nil {
		logger.Println("Robot log: can't listen on port " + Port + ": " + err.Error())
		return
	}
	logger.Println("Robot log: listening on port " + Port)
	for {
		c, err := ln.Accept()
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		go handle(c)
	}
}

// the name a source is stored under: its serial, or its address when it sent none
func addrName(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		host = a.String()
	}
	host = strings.ToLower(strings.NewReplacer(":", "-", "%", "-").Replace(host))
	if !sourceRe.MatchString(host) {
		return "unknown"
	}
	return host
}

func handle(c net.Conn) {
	defer c.Close()
	name := addrName(c.RemoteAddr())
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 4096), maxLine)
	w := &dayWriter{}
	defer w.close()
	first := true
	for {
		c.SetReadDeadline(time.Now().Add(15 * time.Minute))
		if !sc.Scan() {
			return
		}
		line := sc.Text()
		if first {
			first = false
			if strings.HasPrefix(line, "#wally ") {
				for _, f := range strings.Fields(line[7:]) {
					if v, ok := strings.CutPrefix(f, "esn="); ok && esnRe.MatchString(strings.ToLower(v)) {
						name = strings.ToLower(v)
					}
				}
				continue
			}
		}
		line = prefixRe.ReplaceAllString(line, "")
		w.write(name, line)
		noteLine(name, line)
	}
}

// dayWriter appends to the current day's file of one source and stops at maxDay bytes a day.
type dayWriter struct {
	f      *os.File
	path   string
	size   int64
	capped bool
}

func (d *dayWriter) close() {
	if d.f != nil {
		d.f.Close()
		d.f = nil
	}
}

func (d *dayWriter) write(name, line string) {
	p := filepath.Join(Dir, name, time.Now().Format("2006-01-02")+".log")
	if p != d.path {
		d.close()
		d.path, d.capped = p, false
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return
		}
		d.f = f
		d.size = 0
		if st, err := f.Stat(); err == nil {
			d.size = st.Size()
		}
	}
	if d.f == nil || d.capped {
		return
	}
	if d.size+int64(len(line))+1 > maxDay {
		d.capped = true
		line = "(wire-pod: this day's log reached 50 MB, the rest of the day is not kept)"
	}
	writeMu.Lock()
	n, _ := d.f.WriteString(line + "\n")
	writeMu.Unlock()
	d.size += int64(n)
}

func cleanLoop() {
	for {
		clean()
		time.Sleep(time.Hour)
	}
}

// clean deletes the days that are older than a week (today and the 6 days before it are kept)
func clean() {
	oldest := time.Now().AddDate(0, 0, -(keepDays - 1)).Format("2006-01-02")
	sources, _ := os.ReadDir(Dir)
	for _, s := range sources {
		if !s.IsDir() {
			continue
		}
		days, _ := os.ReadDir(filepath.Join(Dir, s.Name()))
		for _, d := range days {
			day := strings.TrimSuffix(d.Name(), ".log")
			if dayRe.MatchString(day) && day < oldest {
				os.Remove(filepath.Join(Dir, s.Name(), d.Name()))
			}
		}
		if rest, _ := os.ReadDir(filepath.Join(Dir, s.Name())); len(rest) == 0 {
			os.Remove(filepath.Join(Dir, s.Name()))
		}
	}
}

func listDays(source string) []string {
	days := []string{}
	files, _ := os.ReadDir(filepath.Join(Dir, source))
	for _, f := range files {
		day := strings.TrimSuffix(f.Name(), ".log")
		if !f.IsDir() && dayRe.MatchString(day) {
			days = append(days, day)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	return days
}

// List gives the days with a log for every robot, newest first.
func List() map[string][]string {
	robots := map[string][]string{}
	sources, _ := os.ReadDir(Dir)
	for _, s := range sources {
		if s.IsDir() && sourceRe.MatchString(s.Name()) {
			if days := listDays(s.Name()); len(days) > 0 {
				robots[s.Name()] = days
			}
		}
	}
	return robots
}

func openDay(source, day string) (*os.File, error) {
	source = strings.ToLower(source)
	if !sourceRe.MatchString(source) || strings.Contains(source, "..") || !dayRe.MatchString(day) {
		return nil, errBadName
	}
	return os.Open(filepath.Join(Dir, source, day+".log"))
}

// Last gives the last n lines of a robot's day.
func Last(source, day string, n int) ([]byte, error) {
	f, err := openDay(source, day)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return tail(f, n), nil
}

// WirePodTarget is the host:port a robot's remote log points at to send its log here.
func WirePodTarget() string {
	return vars.GetOutboundIP().String() + ":" + Port
}

// GET /api-robotlog/events?serial=ESN: restarts, error numbers and crashes (events.go)
// GET /api-robotlog/list: {"robots": {"<esn or address>": ["YYYY-MM-DD", ...newest first]}, "wirepod": "ip:8085"}
// GET /api-robotlog/get?serial=ESN&day=YYYY-MM-DD[&lines=N][&download=1]: the day's text (the last N lines,
// 1000 by default; all of it with lines=0 or download=1)
func apiHandler(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimPrefix(r.URL.Path, "/api-robotlog/") {
	case "events":
		eventsHandler(w, r)
	case "list":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"robots": List(), "wirepod": WirePodTarget()})
	case "get":
		source := strings.ToLower(r.FormValue("serial"))
		day := r.FormValue("day")
		f, err := openDay(source, day)
		if err == errBadName {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, "no log for that day", http.StatusNotFound)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		lines := 1000
		if v := r.FormValue("lines"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				lines = n
			}
		}
		if r.FormValue("download") == "1" {
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.log\"", source, day))
			lines = 0
		}
		if lines == 0 {
			io.Copy(w, f)
			return
		}
		w.Write(tail(f, lines))
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

// tail returns the last n lines of f, reading at most 8 MB from its end
func tail(f *os.File, n int) []byte {
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	start := st.Size() - 8<<20
	if start < 0 {
		start = 0
	}
	buf := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return nil
	}
	end := len(buf)
	if end > 0 && buf[end-1] == '\n' {
		end--
	}
	count := 0
	for i := end - 1; i >= 0; i-- {
		if buf[i] == '\n' {
			count++
			if count == n {
				return buf[i+1:]
			}
		}
	}
	return buf
}
