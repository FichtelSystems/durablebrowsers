package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// browser_evaluate runs the caller's own script in the page's main world, where the page's own variables and functions are: that is what an agent that debugs a web app means.

// EvalWait is the time a script has when the call names none, MaxEvalWait the most it can ask for.
var EvalWait = 10 * time.Second

const MaxEvalWait = 30 * time.Second

// evalGroup is the group of the remote objects one call made: released when it ends.
const evalGroup = "durablebrowsers-eval"

// maxEvalChars is the longest result the page keeps for paging, and the serialiser cuts a longer one in the page already.
const maxEvalChars = 256 << 10

// DefaultEvalChars is the part of a result an answer holds.
const DefaultEvalChars = 4000

// serialise is called on what the expression answered.
const serialise = `async function (el) {
	/* durablebrowsers evaluate */
	let v = this
	if (typeof v === 'function') v = await v(el)
	else if (el !== undefined) throw new TypeError('with a ref, give a function that takes the element')
	else v = await v // replMode does not await a promise the expression answers
	if (typeof v === 'number' && !isFinite(v)) return {s: String(v), n: String(v).length}
	const seen = new WeakSet()
	const s = JSON.stringify(v, function (k, x) {
		switch (typeof x) {
		case 'bigint': return x + 'n'
		case 'function': return '[function ' + x.name + ']'
		case 'symbol': return String(x)
		case 'number': if (!isFinite(x)) return String(x)
		}
		if (x instanceof Error) return x.name + ': ' + x.message
		if (typeof Node !== 'undefined' && x instanceof Node) return '[' + x.nodeName + ']'
		if (x instanceof Map) return {'[Map]': Array.from(x)}
		if (x instanceof Set) return {'[Set]': Array.from(x)}
		if (x !== null && typeof x === 'object') {
			if (seen.has(x)) return '[circular or repeated]'
			seen.add(x)
		}
		return x
	})
	if (s === undefined) return {s: '', n: -1}
	return {s: s.slice(0, 262144), n: s.length}
}`

// EvalResult is what a script answered, or how it ended.
type EvalResult struct {
	Text     string // the value as JSON, or what it threw
	Threw    bool   // Text is an error the script threw
	TimedOut bool   // the script was stopped
}

type EvalPage struct {
	Text   string
	Total  int // characters of the whole
	Next   int // where the next part starts, 0 when this is the last
	Threw  bool
	Cut    bool // the page itself kept only the first characters
	Offset int
}

// Evaluate runs a script in the page's main world: an expression, or a function that is called (with the element of ref when there is one) and whose promise is awaited. timeout is 0 for EvalWait.
func (p *Page) Evaluate(ctx context.Context, expr, ref string, timeout time.Duration) (EvalResult, error) {
	if strings.TrimSpace(expr) == "" {
		return EvalResult{}, errors.New("expression is empty")
	}
	// A session given a secret runs no script on any tab until it sleeps or closes, and a session that ran one takes no secret (secret.go).
	if p.SecretFilled() {
		return EvalResult{}, ErrSecretFilled
	}
	p.book.Load().setScripted()
	if timeout <= 0 {
		timeout = EvalWait
	}
	timeout = min(timeout, MaxEvalWait)
	var n node
	if ref != "" {
		var err error
		if n, err = p.node(ref); err != nil {
			return EvalResult{}, err
		}
		if n.session(p) != p.s {
			return EvalResult{}, fmt.Errorf("%s is in a frame of another site, whose page the daemon cannot give a script", ref)
		}
	}
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer rcancel()
		_ = p.s.Call(rctx, "Runtime.releaseObjectGroup", map[string]any{"objectGroup": evalGroup}, nil)
	}()
	res, err := p.runScript(actx, expr, n, ref, timeout)
	if err != nil && ctx.Err() == nil && (actx.Err() != nil || errors.Is(err, errTerminated)) {
		// Our deadline, not the caller's: stop what still runs.
		tctx, tcancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer tcancel()
		_ = p.s.Call(tctx, "Runtime.terminateExecution", nil, nil)
		return EvalResult{Text: fmt.Sprintf("timed out after %s: the script was stopped", timeout.Round(100*time.Millisecond)), TimedOut: true}, nil
	}
	if err != nil {
		return EvalResult{}, err
	}
	p.mu.Lock()
	p.evalLast, p.evalThrew, p.evalCut = res.Text, res.Threw, res.cut
	p.mu.Unlock()
	return res.EvalResult, nil
}

type evalOut struct {
	EvalResult
	cut bool
}

type exceptionDetails struct {
	Text      string `json:"text"`
	Exception *struct {
		Description string          `json:"description"`
		Value       json.RawMessage `json:"value"`
	} `json:"exception"`
}

// say is what a script threw, in a few lines: the error's own words and the top of its stack.
func (d exceptionDetails) say() string {
	text := d.Text
	if d.Exception != nil {
		switch {
		case d.Exception.Description != "":
			lines := strings.SplitN(d.Exception.Description, "\n", 4)
			text = strings.Join(lines[:min(len(lines), 3)], "\n")
		case len(d.Exception.Value) > 0:
			text = remoteObject{Type: "string", Value: d.Exception.Value}.text()
		}
	}
	return "threw: " + clipChars(text, 500)
}

func (p *Page) runScript(ctx context.Context, expr string, n node, ref string, timeout time.Duration) (evalOut, error) {
	var first struct {
		Result struct {
			Type     string          `json:"type"`
			Subtype  string          `json:"subtype"`
			ObjectID string          `json:"objectId"`
			Value    json.RawMessage `json:"value"`
			Unserial string          `json:"unserializableValue"`
		} `json:"result"`
		Exception *exceptionDetails `json:"exceptionDetails"`
	}
	params := map[string]any{
		"expression": expr, "awaitPromise": true, "returnByValue": false, "generatePreview": false,
		"replMode": true, "objectGroup": evalGroup, "timeout": timeout.Milliseconds(),
	}
	if err := p.s.Call(ctx, "Runtime.evaluate", params, &first); err != nil {
		return evalOut{}, evalError(err)
	}
	if first.Exception != nil {
		return evalOut{EvalResult: EvalResult{Text: first.Exception.say(), Threw: true}}, nil
	}
	r := first.Result
	withRef := ref != ""
	if r.ObjectID == "" {
		if withRef {
			return evalOut{EvalResult: EvalResult{Text: "threw: with a ref, give a function that takes the element", Threw: true}}, nil
		}
		// A primitive: its value is JSON already, or one JSON has no word for.
		switch {
		case len(r.Value) > 0:
			return evalOut{EvalResult: EvalResult{Text: string(r.Value)}}, nil
		case r.Unserial != "":
			return evalOut{EvalResult: EvalResult{Text: r.Unserial}}, nil
		}
		return evalOut{EvalResult: EvalResult{Text: "undefined"}}, nil
	}
	call := map[string]any{
		"objectId": r.ObjectID, "functionDeclaration": serialise, "returnByValue": true,
		"awaitPromise": true, "objectGroup": evalGroup,
	}
	if withRef {
		var obj struct {
			Object struct {
				ObjectID string `json:"objectId"`
			} `json:"object"`
		}
		// Without a context, DOM.resolveNode gives the main world's object.
		if err := p.s.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": n.backend, "objectGroup": evalGroup}, &obj); err != nil {
			return evalOut{}, gone(ref, n, err)
		}
		call["arguments"] = []map[string]any{{"objectId": obj.Object.ObjectID}}
	}
	var second struct {
		Result struct {
			Value struct {
				S string `json:"s"`
				N int    `json:"n"`
			} `json:"value"`
		} `json:"result"`
		Exception *exceptionDetails `json:"exceptionDetails"`
	}
	if err := p.s.Call(ctx, "Runtime.callFunctionOn", call, &second); err != nil {
		return evalOut{}, evalError(err)
	}
	if second.Exception != nil {
		return evalOut{EvalResult: EvalResult{Text: second.Exception.say(), Threw: true}}, nil
	}
	v := second.Result.Value
	if v.N < 0 {
		return evalOut{EvalResult: EvalResult{Text: "undefined"}}, nil
	}
	return evalOut{EvalResult: EvalResult{Text: v.S}, cut: v.N > maxEvalChars}, nil
}

// errTerminated is a script that Chrome stopped at the call's own timeout.
var errTerminated = errors.New("page: the script was stopped")

// evalError keeps the browser's words out of an error about a script that was not run: they can hold the caller's source or what the page holds.
func evalError(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Execution was terminated"):
		return errTerminated
	case strings.Contains(msg, "Cannot find context"), strings.Contains(msg, "Inspected target navigated"):
		return errors.New("the page navigated while the script ran: run it again")
	}
	return errors.New("page: the script could not be run")
}

// EvalPart reads a part of the last result from a character offset, so a long result is read without running its script again.
func (p *Page) EvalPart(offset, max int) (EvalPage, error) {
	p.mu.Lock()
	text, threw, cut := p.evalLast, p.evalThrew, p.evalCut
	p.mu.Unlock()
	if text == "" && !threw {
		return EvalPage{}, errors.New("no result to page: no script ran on this session yet")
	}
	return pageText(text, offset, max, threw, cut)
}

func pageText(text string, offset, max int, threw, cut bool) (EvalPage, error) {
	if max <= 0 {
		max = DefaultEvalChars
	}
	max = min(max, 20000)
	runes := []rune(text)
	if offset < 0 || offset > len(runes) {
		return EvalPage{}, fmt.Errorf("offset is 0 to %s", strconv.Itoa(len(runes)))
	}
	end := min(offset+max, len(runes))
	out := EvalPage{Text: string(runes[offset:end]), Total: len(runes), Threw: threw, Cut: cut, Offset: offset}
	if end < len(runes) {
		out.Next = end
	}
	return out, nil
}
