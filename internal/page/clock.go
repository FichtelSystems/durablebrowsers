package page

import (
	"context"
	"fmt"
	"time"
)

// The page's clock, held by the daemon, for browser_animation's stepped motion.
const clockScript = `(() => { // durablebrowsers clock
	const w = window
	const real = {
		raf: w.requestAnimationFrame, caf: w.cancelAnimationFrame,
		st: w.setTimeout, ct: w.clearTimeout, si: w.setInterval, ci: w.clearInterval,
		date: Date.now,
	}
	const t0 = performance.now()
	const d0 = real.date.call(Date)
	const FRAME = 1000 / 60
	let now = t0, seq = 0
	const timers = new Map()
	const frames = new Map()
	const fire = (fn, args) => {
		try {
			if (typeof fn === 'function') fn(...args); else (0, eval)(String(fn))
		} catch (e) { if (w.reportError) w.reportError(e) }
	}
	const tick = () => t0 + (Math.floor((now - t0) / FRAME + 1e-9) + 1) * FRAME
	const add = (fn, d, a, every) => {
		const id = 1e6 + ++seq
		timers.set(id, {at: now + Math.max(+d || 0, 0), fn, a, every: every ? Math.max(+d || 0, 1) : 0})
		return id
	}
	const drop = (id, clear) => { timers.delete(id); frames.delete(id); clear.call(w, id) }
	Object.defineProperty(performance, 'now', {value: () => now, configurable: true, writable: true})
	Date.now = () => d0 + (now - t0)
	w.setTimeout = (fn, d, ...a) => add(fn, d, a, false)
	w.setInterval = (fn, d, ...a) => add(fn, d, a, true)
	w.clearTimeout = id => drop(id, real.ct)
	w.clearInterval = id => drop(id, real.ci)
	w.requestAnimationFrame = fn => { const id = 1e6 + ++seq; frames.set(id, fn); return id }
	w.cancelAnimationFrame = id => drop(id, real.caf)
	return {
		advance(ms) {
			const end = now + ms
			for (;;) {
				let at = Infinity, id = 0
				for (const [i, t] of timers) if (t.at < at) { at = t.at; id = i }
				const frame = frames.size > 0 ? tick() : Infinity
				if (Math.min(at, frame) > end) break
				if (at <= frame) {
					const t = timers.get(id)
					now = at
					if (t.every) t.at += t.every; else timers.delete(id)
					fire(t.fn, t.a)
				} else {
					now = frame
					const due = [...frames.values()]
					frames.clear()
					for (const fn of due) fire(fn, [now])
				}
			}
			now = end
		},
		stop() {
			w.setTimeout = real.st; w.clearTimeout = real.ct
			w.setInterval = real.si; w.clearInterval = real.ci
			w.requestAnimationFrame = real.raf; w.cancelAnimationFrame = real.caf
			delete performance.now
			Date.now = real.date
			for (const t of timers.values()) {
				if (t.every) real.si.call(w, () => fire(t.fn, t.a), t.every)
				else real.st.call(w, () => fire(t.fn, t.a), Math.max(t.at - now, 0))
			}
			for (const fn of frames.values()) real.raf.call(w, ts => fire(fn, [ts]))
			timers.clear(); frames.clear()
		},
	}
})()`

// clock is the daemon's hold on the page's clock: the controller object.
type clock struct {
	p   *Page
	obj string
}

// startClock puts the daemon's clock in place of the page's, standing still.
func (p *Page) startClock(ctx context.Context) (*clock, error) {
	var res struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": clockScript}, &res); err != nil {
		return nil, fmt.Errorf("page: clock: %w", err)
	}
	if res.ExceptionDetails != nil || res.Result.ObjectID == "" {
		return nil, fmt.Errorf("page: clock: the page did not take it")
	}
	return &clock{p: p, obj: res.Result.ObjectID}, nil
}

// step lets d of the page's time pass: its callbacks that fall in it run.
func (c *clock) step(ctx context.Context, d time.Duration) error {
	var res callResult
	params := map[string]any{
		"objectId": c.obj, "functionDeclaration": "function(ms) { this.advance(ms) }",
		"arguments": []map[string]any{{"value": d.Milliseconds()}}, "returnByValue": true,
	}
	if err := c.p.s.Call(ctx, "Runtime.callFunctionOn", params, &res); err != nil {
		return fmt.Errorf("page: clock: %w", err)
	}
	if err := res.read(nil); err != nil {
		return fmt.Errorf("page: clock: %w", err)
	}
	return nil
}

// stop gives the page its own clock back, with the callbacks it was still waiting for.
func (c *clock) stop(ctx context.Context) {
	_ = c.p.s.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": c.obj, "functionDeclaration": "function() { this.stop() }"}, nil)
	_ = c.p.s.Call(ctx, "Runtime.releaseObject", map[string]any{"objectId": c.obj}, nil)
}
