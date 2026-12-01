package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"syscall/js"
	_ "time/tzdata" // the host has no zone database
)

func main() {
	// The allowlist rejects roots as broad as the home directory.
	if os.Getenv("HOME") == "" {
		os.Setenv("HOME", "/home/browser")
	}
	// Collect less often than by default: the import is CPU bound and its live
	// heap is far below the memory limit of a browser tab.
	debug.SetGCPercent(200)
	var s session
	busy := make(chan struct{}, 1) // one operation at a time over the same store
	// export registers a function with an argument done(error, result), at the
	// position given.
	// prepare reads the arguments on the host's call; the rest runs later,
	// because file reads are asynchronous and the callback must not block.
	export := func(name string, at int, prepare func(args []js.Value) func() (any, error)) {
		js.Global().Set(name, js.FuncOf(func(_ js.Value, args []js.Value) any {
			work, done := prepare(args), args[at]
			go func() {
				busy <- struct{}{}
				defer func() { <-busy }()
				out, err := guard(work)
				if err != nil {
					done.Invoke(err.Error(), js.Null())
					return
				}
				done.Invoke(js.Null(), out)
			}()
			return nil
		}))
	}
	export("agentopsRun", 1, func(args []js.Value) func() (any, error) {
		input := args[0].String()
		var progress func(Progress)
		if len(args) > 2 && args[2].Type() == js.TypeFunction {
			callback := args[2]
			progress = func(p Progress) {
				if b, err := json.Marshal(p); err == nil {
					callback.Invoke(string(b))
				}
			}
		}
		return func() (any, error) { return handle(&s, input, progress) }
	})
	export("agentopsSaveState", 0, func([]js.Value) func() (any, error) {
		return func() (any, error) {
			state, err := s.save()
			if err != nil || state == nil {
				return js.Null(), err
			}
			out := js.Global().Get("Uint8Array").New(len(state))
			js.CopyBytesToJS(out, state)
			return out, nil
		}
	})
	export("agentopsLoadState", 1, func(args []js.Value) func() (any, error) {
		state := make([]byte, args[0].Length())
		js.CopyBytesToGo(state, args[0])
		return func() (any, error) { return js.Null(), s.load(state) }
	})
	// Reads the text of some sessions, sanitized; the session is not touched.
	export("agentopsReadSession", 1, func(args []js.Value) func() (any, error) {
		input := args[0].String()
		return func() (any, error) {
			var req ReadRequest
			if err := json.Unmarshal([]byte(input), &req); err != nil {
				return nil, errors.New("invalid request")
			}
			res, err := readSessions(context.Background(), req)
			if err != nil {
				return nil, err
			}
			b, err := json.Marshal(res)
			return string(b), err
		}
	})
	select {}
}

func guard(work func() (any, error)) (out any, err error) {
	defer func() {
		if p := recover(); p != nil { // the panic value may quote a log line
			err = errors.New("internal error")
		}
	}()
	return work()
}

func handle(s *session, input string, progress func(Progress)) (string, error) {
	var req Request
	if err := json.Unmarshal([]byte(input), &req); err != nil {
		return "", fmt.Errorf("invalid request: %w", err)
	}
	res, err := s.run(context.Background(), req, progress)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	return string(b), err
}
