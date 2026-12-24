//! The page's clock in our hand, for motion that a script draws: time passes only when it is let.

use std::time::Duration;

use serde_json::{Value, json};

use crate::error::fail;
use crate::{Page, Result};

/// Runs in the page's own world, whose functions it takes the place of.
const SCRIPT: &str = r"(() => { // durablebrowsers clock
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
})()";

/// The hold on a page's clock, which stands still from the start. [`stop`](Clock::stop) gives it back.
#[derive(Clone)]
pub(crate) struct Clock {
    page: Page,
    object: String,
}

impl Clock {
    pub(crate) async fn start(page: &Page) -> Result<Clock> {
        let took: Value = page
            .session()
            .call("Runtime.evaluate", json!({"expression": SCRIPT}))
            .await?;
        match took["result"]["objectId"].as_str() {
            Some(object) if took["exceptionDetails"].is_null() => Ok(Clock {
                page: page.clone(),
                object: object.into(),
            }),
            _ => fail!(
                Script,
                "the page does not let its clock be held: look at it without every and frames"
            ),
        }
    }

    /// Lets time pass: what the page waited for in it happens.
    pub(crate) async fn step(&self, time: Duration) -> Result<()> {
        let stepped = self
            .run(
                "function(ms) { this.advance(ms) }",
                json!([{"value": time.as_millis() as u64}]),
            )
            .await?;
        if !stepped["exceptionDetails"].is_null() {
            fail!(Script, "the page's clock could not be moved on");
        }
        Ok(())
    }

    /// Gives the page its clock back, with what it still waits for.
    pub(crate) async fn stop(&self) {
        let _ = self.run("function() { this.stop() }", json!([])).await;
        let _ = self
            .page
            .session()
            .tell("Runtime.releaseObject", json!({"objectId": self.object}))
            .await;
    }

    async fn run(&self, function: &str, args: Value) -> Result<Value> {
        Ok(self
            .page
            .session()
            .call(
                "Runtime.callFunctionOn",
                json!({
                    "objectId": self.object,
                    "functionDeclaration": function,
                    "arguments": args,
                    "returnByValue": true,
                }),
            )
            .await?)
    }
}
