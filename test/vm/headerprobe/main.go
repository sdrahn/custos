// headerprobe is both ends of one check of the OpenShell tests
// (test/openshell/run-spike.sh, #390): under OpenShell's gateway-wide
// policy lock, the gateway token reaches the gateway and no other
// endpoint, in particular not an inspected model endpoint nor an extra
// inspected rest rule (a package index). It never prints or records a
// value, only its kind. It uses the standard library only.
//
//	headerprobe serve [--listen ADDR]... [--listen-tls ADDR --cert FILE --key FILE]... --log FILE
//	    answers every request 200 {"ok":true}, on plain HTTP or HTTPS, and
//	    appends one JSON line per request to FILE: the address it came in
//	    on, the method, the path, the kind of its Authorization header,
//	    and the names of the headers that carried a token.
//	headerprobe env VAR
//	    prints the kind of VAR's value in this process's environment.
//	headerprobe send --url URL [--method GET] [--env VAR] [--mcp-initialize] [--mcp-version V]
//	    sends one request, with "Authorization: Bearer <VAR's value>" when
//	    --env is given, and prints "status N". --mcp-initialize: an MCP
//	    initialize request (a POST), as a client opens a session. A POST
//	    without it sends a small chat completion request. When the answer
//	    is not a 2xx and its body is a JSON object whose "error" is a code
//	    (lower case, digits and "_", as OpenShell's proxy writes them), the
//	    line is "status N code": "status 403 credential_endpoint_mismatch".
//	    Its last line is always "status …", or "no answer: …" when none
//	    came. Exit status 0 when an answer came, 1 when none did, 3 when
//	    VAR is empty.
//
// The kinds: none (empty), placeholder (OpenShell's, openshell:…), jwt
// (three dot-separated base64url parts, as the test issuer's tokens),
// other.
package main

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "serve":
		os.Exit(serve(os.Args[2:]))
	case "env":
		if len(os.Args) != 3 {
			usage()
		}
		fmt.Println(Kind(os.Getenv(os.Args[2])))
	case "send":
		os.Exit(send(os.Args[2:], os.Stdout))
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: headerprobe serve [--listen ADDR]... [--listen-tls ADDR --cert FILE --key FILE]... --log FILE
       headerprobe env VAR
       headerprobe send --url URL [--method GET] [--env VAR] [--mcp-initialize] [--mcp-version V]`)
	os.Exit(2)
}

// Kind is what a value carries, never the value itself.
func Kind(v string) string {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return "none"
	case strings.HasPrefix(v, "openshell:"):
		return "placeholder"
	case isJWT(v):
		return "jwt"
	}
	return "other"
}

func isJWT(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 || parts[2] == "" {
		return false
	}
	for _, p := range parts[:2] {
		if p == "" {
			return false
		}
		if _, err := base64.RawURLEncoding.DecodeString(p); err != nil {
			return false
		}
	}
	return true
}

// authKind is the kind of an Authorization header's value, without its
// scheme.
func authKind(h string) string {
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return Kind(h[7:])
	}
	return Kind(h)
}

// A Record is what serve writes for one request.
type Record struct {
	Listen        string   `json:"listen"`
	Method        string   `json:"method"`
	Path          string   `json:"path"`
	Authorization string   `json:"authorization"`
	TokenHeaders  []string `json:"token_headers,omitempty"`
}

func record(listen string, r *http.Request) Record {
	rec := Record{Listen: listen, Method: r.Method, Path: r.URL.Path, Authorization: authKind(r.Header.Get("Authorization"))}
	for name, values := range r.Header {
		for _, v := range values {
			if authKind(v) == "jwt" {
				rec.TokenHeaders = append(rec.TokenHeaders, name)
				break
			}
		}
	}
	sort.Strings(rec.TokenHeaders)
	return rec
}

type addrs []string

func (a *addrs) String() string     { return strings.Join(*a, ",") }
func (a *addrs) Set(v string) error { *a = append(*a, v); return nil }

// handler answers every request and writes its Record to w.
func handler(listen string, mu *sync.Mutex, w io.Writer) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		b, _ := json.Marshal(record(listen, r))
		mu.Lock()
		_, _ = w.Write(append(b, '\n'))
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"ok":true}`+"\n")
	})
}

func serve(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var plain, secure addrs
	fs.Var(&plain, "listen", "an address to answer plain HTTP on (repeatable)")
	fs.Var(&secure, "listen-tls", "an address to answer HTTPS on (repeatable)")
	cert := fs.String("cert", "", "the HTTPS listeners' certificate (PEM)")
	key := fs.String("key", "", "its key (PEM)")
	logPath := fs.String("log", "", "the file the records go to")
	_ = fs.Parse(args)
	if *logPath == "" || len(plain)+len(secure) == 0 || (len(secure) > 0 && (*cert == "" || *key == "")) {
		usage()
	}
	f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var mu sync.Mutex
	errs := make(chan error, len(plain)+len(secure))
	start := func(ln net.Listener, a string) {
		srv := &http.Server{Handler: handler(a, &mu, f), ReadHeaderTimeout: 10 * time.Second}
		go func() { errs <- srv.Serve(ln) }()
	}
	for _, a := range plain {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		start(ln, a)
	}
	if len(secure) > 0 {
		c, err := tls.LoadX509KeyPair(*cert, *key)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, a := range secure {
			ln, err := tls.Listen("tcp", a, &tls.Config{Certificates: []tls.Certificate{c}, MinVersion: tls.VersionTLS12})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			start(ln, a)
		}
	}
	fmt.Fprintln(os.Stderr, <-errs)
	return 1
}

func send(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	url := fs.String("url", "", "where to send the request")
	method := fs.String("method", http.MethodGet, "its method")
	env := fs.String("env", "", "the variable whose value goes into the Authorization header")
	initialize := fs.Bool("mcp-initialize", false, "an MCP initialize request")
	version := fs.String("mcp-version", "2025-06-18", "the MCP revision of the initialize request")
	_ = fs.Parse(args)
	if *url == "" {
		usage()
	}
	m, body := *method, []byte(nil)
	if *initialize {
		m = http.MethodPost
		body, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
			"protocolVersion": *version, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "headerprobe", "version": "1"},
		}})
	} else if m == http.MethodPost {
		body = []byte(`{"model":"probe","messages":[{"role":"user","content":"probe"}]}`)
	}
	req, err := http.NewRequest(m, *url, bytes.NewReader(body))
	if err != nil {
		fmt.Fprintln(out, "no request:", err)
		return 1
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if *initialize {
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	if *env != "" {
		v := os.Getenv(*env)
		if v == "" {
			fmt.Fprintf(out, "%s: none\n", *env)
			return 3
		}
		req.Header.Set("Authorization", "Bearer "+v)
	}
	// The default transport, as the agent's: the sandbox's proxy settings,
	// if it has any, apply.
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		fmt.Fprintln(out, "no answer:", err)
		return 1
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if code := ErrorCode(resp.StatusCode, b); code != "" {
		fmt.Fprintf(out, "status %d %s\n", resp.StatusCode, code)
		return 0
	}
	fmt.Fprintf(out, "status %d\n", resp.StatusCode)
	return 0
}

// ErrorCode is the "error" of a refusal's JSON body when it is a code, and
// "" otherwise: never free text, which could carry a value.
func ErrorCode(status int, body []byte) string {
	if status >= 200 && status < 300 {
		return ""
	}
	var v struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	s, ok := v.Error.(string)
	if !ok || s == "" || len(s) > 64 {
		return ""
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return ""
		}
	}
	return s
}
