// Package relay is the host side of an agent in an OpenShell sandbox
// (CONTRACT.md §3a, §16a): it owns the agent's socket
// /run/agents/<name>/api.sock, identifies callers by SO_PEERCRED, and
// relays to the agent's control API through OpenShell's port forward,
// passing the caller with the shared secret. It also turns the agent's
// records from OpenShell's log stream into journal records on the host.
package relay

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/sdrahn/custos/internal/journal"
	"github.com/sdrahn/custos/internal/peercred"
)

// Handler relays to upstream (http://127.0.0.1:<forwarded port>).
// Callers come from SO_PEERCRED (peercred.ConnContext on the server);
// any relay headers a caller sends are dropped.
func Handler(upstream *url.URL, secret string) http.Handler {
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.Out.Header.Del(peercred.HeaderCaller)
			pr.Out.Header.Del(peercred.HeaderSecret)
			c, _ := peercred.From(pr.In.Context())
			pr.Out.Header.Set(peercred.HeaderCaller, fmt.Sprintf("%d:%s", c.UID, c.Name))
			pr.Out.Header.Set(peercred.HeaderSecret, secret)
		},
		FlushInterval: -1, // AG-UI and run_sse stream
		// Only to the forward: the secret goes with each request (peer.go).
		Transport: transport(),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := peercred.From(r.Context()); !ok {
			http.Error(w, "caller unknown", http.StatusForbidden)
			return
		}
		p.ServeHTTP(w, r)
	})
}

// MaxLine is the longest line of the log stream that is read as a
// record, in bytes. A record is far shorter: a diagnosis report, its
// largest field, has at most 64 KiB.
const MaxLine = 1 << 20

// Bridge reads the agent's log stream (JSON lines, CONTRACT.md §10)
// and writes each record of contract 1 to log. Other lines (OpenShell's
// own, the agent's plain output) are skipped. A stream may prefix lines
// (a timestamp, the sandbox name): the record is the JSON object from
// the first '{'. It returns the number of records written.
func Bridge(r io.Reader, name string, log journal.Logger) (int, error) {
	return BridgeSkipping(r, name, log, nil)
}

// BridgeSkipping is Bridge, and tells skipped (if not nil) of each line
// longer than MaxLine, with its length. Such a line is no record and is
// passed over, to its end: the sandbox writes the stream, and one long
// line must not end the records of everything after it (security review
// before 1.0, I3).
func BridgeSkipping(r io.Reader, name string, log journal.Logger, skipped func(size int)) (int, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	n := 0
	var line []byte
	for {
		line = line[:0]
		size := 0
		var err error
		for {
			var part []byte
			part, err = br.ReadSlice('\n')
			size += len(part)
			if size <= MaxLine {
				line = append(line, part...)
			}
			if err != bufio.ErrBufferFull {
				break
			}
		}
		switch {
		case size > MaxLine:
			if skipped != nil {
				skipped(size)
			}
		case record(line, name, log):
			n++
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// record writes the line's record to log, if it is one of the agent's.
func record(b []byte, name string, log journal.Logger) bool {
	line := string(b)
	i := strings.IndexByte(line, '{')
	if i < 0 {
		return false
	}
	var m map[string]any
	if json.Unmarshal([]byte(line[i:]), &m) != nil {
		return false
	}
	if m["contract"] != "1" || m["name"] != name {
		return false
	}
	// Only what an agent host writes: the relay writes as root, and
	// root's records of agent-admin's events (reviews, feedback,
	// permissions, stops) are trusted (security review H1).
	event, _ := m["event"].(string)
	if !journal.HostEvents[event] {
		return false
	}
	msg, _ := m["message"].(string)
	f := journal.Fields{}
	for k, v := range m {
		switch k {
		case "contract", "name", "event", "message", "message_id":
			continue
		}
		s, ok := v.(string)
		if !ok || !journal.ValidField(strings.ToUpper(k)) || k != strings.ToLower(k) {
			continue
		}
		f[strings.ToUpper(k)] = s
	}
	log.Log(event, msg, f)
	return true
}
