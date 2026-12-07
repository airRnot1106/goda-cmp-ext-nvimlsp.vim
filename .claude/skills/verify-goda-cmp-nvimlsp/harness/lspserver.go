package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

// The fake language server: a process of its own that speaks LSP over stdio,
// so that Neovim's own transport, position encodings and text sync are used.
// What it answers is in scenarios.go. It finds the text before the cursor from
// the position in its encoding, so a wrong position or a missed text change
// gives no candidates.

type server struct {
	scenario
	dir, name string
	out       sync.Mutex
	logMu     sync.Mutex
	text      map[string]string
	completed map[string]string // completion request id -> text before the cursor
	lastID    int
}

type dict = map[string]any

func runServer(journey, name, dir string) error {
	sc, ok := scenarios[journey+"/"+name]
	if !ok {
		return fmt.Errorf("no scenario %s/%s", journey, name)
	}
	s := &server{scenario: sc, dir: dir, name: name, text: map[string]string{}, completed: map[string]string{}}
	r := bufio.NewReader(os.Stdin)
	for {
		length := 0
		for {
			h, err := r.ReadString('\n')
			if err != nil {
				return nil // Neovim is gone
			}
			h = strings.TrimSpace(h)
			if h == "" {
				break
			}
			if v, ok := strings.CutPrefix(strings.ToLower(h), "content-length:"); ok {
				length, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil
		}
		var m message
		if err := json.Unmarshal(body, &m); err != nil {
			return err
		}
		if m.Method == "exit" {
			return nil
		}
		s.handle(m)
	}
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
}

type pos struct{ Line, Character int }

func (s *server) send(m dict) {
	m["jsonrpc"] = "2.0"
	b, _ := json.Marshal(m)
	s.out.Lock()
	defer s.out.Unlock()
	fmt.Printf("Content-Length: %d\r\n\r\n%s", len(b), b)
}

func (s *server) log(format string, args ...any) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	f, err := os.OpenFile(filepath.Join(s.dir, s.name+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", args...)
}

func (s *server) handle(m message) {
	var p struct {
		TextDocument   struct{ URI, Text string }
		ContentChanges []struct{ Text string }
		Position       pos
		Context        struct {
			TriggerKind      int
			TriggerCharacter string
		}
		ID           json.RawMessage
		Label        string
		Data         json.RawMessage
		Command      string
		Arguments    json.RawMessage
		Capabilities struct {
			General struct{ PositionEncodings []string }
		}
	}
	json.Unmarshal(m.Params, &p)
	answer := func(v any) { s.send(dict{"id": m.ID, "result": v}) }
	switch m.Method {
	case "initialize":
		if !slices.Contains(p.Capabilities.General.PositionEncodings, s.encoding) {
			s.log("client does not offer %s", s.encoding)
		}
		caps := dict{
			"positionEncoding": s.encoding,
			"textDocumentSync": 1,
			"completionProvider": dict{
				"triggerCharacters": []string{"."},
				"resolveProvider":   s.resolve != nil,
			},
		}
		if s.commands != nil {
			caps["executeCommandProvider"] = dict{"commands": s.commands}
		}
		answer(dict{"capabilities": caps})
	case "shutdown":
		answer(nil)
	case "textDocument/didOpen":
		s.text[p.TextDocument.URI] = p.TextDocument.Text
	case "textDocument/didChange":
		s.text[p.TextDocument.URI] = p.ContentChanges[len(p.ContentChanges)-1].Text
	case "textDocument/completion":
		lines := strings.Split(s.text[p.TextDocument.URI], "\n")
		line := "?"
		if p.Position.Line < len(lines) {
			line = lines[p.Position.Line]
		}
		before := s.before(line, p.Position.Character)
		s.completed[string(m.ID)] = before
		s.log("completion %q at %d:%d trigger %d%s", before, p.Position.Line, p.Position.Character, p.Context.TriggerKind, p.Context.TriggerCharacter)
		result := s.complete(request{s, p.Position, before})
		gate := s.gates[before]
		if gate == "" {
			answer(result)
			return
		}
		go func() {
			for !exists(filepath.Join(s.dir, gate)) {
				time.Sleep(2 * time.Millisecond)
			}
			s.log("gate %s opened: answering %q", gate, before)
			answer(result)
		}()
	case "completionItem/resolve":
		s.log("resolve %s data %s", p.Label, p.Data)
		item := dict{}
		json.Unmarshal(m.Params, &item)
		for k, v := range s.resolve(p.Label) {
			item[k] = v
		}
		answer(item)
	case "workspace/executeCommand":
		s.log("executeCommand %s %s", p.Command, p.Arguments)
		answer(nil)
		s.lastID++
		s.send(dict{"id": s.lastID, "method": "workspace/applyEdit", "params": dict{"edit": dict{"changes": dict{s.uri(): []dict{insertLine("// " + p.Command)}}}}})
	case "$/cancelRequest":
		if before, ok := s.completed[string(p.ID)]; ok {
			s.log("cancel %q", before)
		}
	case "":
		var r struct{ Applied bool }
		json.Unmarshal(m.Result, &r)
		s.log("applyEdit applied=%v", r.Applied)
	default:
		if len(m.ID) > 0 {
			answer(nil)
		}
	}
}

// uri is the one document of a run.
func (s *server) uri() string {
	for u := range s.text {
		return u
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (s *server) units(text string) int {
	if s.encoding == "utf-8" {
		return len(text)
	}
	return len(utf16.Encode([]rune(text)))
}

func (s *server) before(line string, char int) string {
	for i := range line {
		if s.units(line[:i]) == char {
			return line[:i]
		}
	}
	if s.units(line) == char {
		return line
	}
	return fmt.Sprintf("?%d of %s", char, line)
}

// request is a completion request, for the scenarios.
type request struct {
	s      *server
	at     pos
	before string
}

// span is the range of the cursor's line from the end of the text from to the end of to.
func (r request) span(from, to string) dict {
	return dict{
		"start": dict{"line": r.at.Line, "character": r.s.units(from)},
		"end":   dict{"line": r.at.Line, "character": r.s.units(to)},
	}
}

// insertLine is a TextEdit that adds a line at the top of the buffer.
func insertLine(text string) dict {
	at := dict{"line": 0, "character": 0}
	return dict{"newText": text + "\n", "range": dict{"start": at, "end": at}}
}
