//! Several steps in one call: what an agent knows already it does in one go.

use std::time::Duration;

use page::{Error, Kind, SnapshotOptions, clean};
use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::Instant;

use crate::Result;
use crate::call::{On, Said, stepped};
use crate::fit::fit;
use crate::tool::{Known, Tool, named, near, on_page};

/// All steps together.
const TIME: Duration = Duration::from_secs(100);

/// Tools a step may not be: they answer with pictures, or are about more than this page.
const NOT: &[&str] = &[
    "browser_batch",
    "browser_open",
    "browser_close",
    "browser_profiles",
    "browser_screenshot",
    "browser_watch",
    "browser_animation",
    "browser_render",
    "browser_pdf",
    "browser_fill_secret",
];

pub(crate) const TOOLS: &[Tool] = &[Tool {
    name: "browser_batch",
    title: "Run several steps",
    description: "Run steps in order, stopping at the first error. Answers with each step and what changed. Refs of your last \
        snapshot work until a step changes the document or tab.",
    schema: r#"{"type": "object", "required": ["steps"], "properties": {
        "steps": {"type": "array", "maxItems": 20, "items": {"type": "object", "required": ["tool"], "properties": {
            "tool": {"type": "string", "description": "click, fill…"},
            "args": {"type": "object"}}}},
        {session}}}"#,
    hidden: &["wait"],
    run: on_page!(batch),
    ..Tool::PLAIN
}];

#[derive(Deserialize)]
struct Batch {
    steps: Vec<Step>,
}

#[derive(Deserialize)]
struct Step {
    tool: String,
    #[serde(default)]
    args: Value,
}

async fn batch(on: &On<'_>, a: Batch) -> Result<Said> {
    let count = a.steps.len();
    if count == 0 {
        return Err(wrong("Give at least one step.".to_string()));
    }
    // What is wrong with any step is said before the first one runs.
    let steps: Vec<_> = a
        .steps
        .into_iter()
        .enumerate()
        .map(|(n, step)| checked(n + 1, step))
        .collect::<Result<_>>()?;

    let until = Instant::now() + TIME;
    let mut out = String::new();
    let mut ran = 0;
    let mut failed = false;
    // The step at which refs of the last snapshot ended.
    let mut ended = None;
    for (n, (known, args)) in (1..).zip(steps) {
        let page = on.turn.page();
        let epoch = page.ref_epoch();
        let name = known.tool.name.trim_start_matches("browser_");
        let step = On {
            page: page.clone(),
            step: true,
            ..*on
        };
        let result = match ended {
            Some(at) if names_refs(&args) => Err(Error::new(
                Kind::StaleRef,
                format!(
                    "a ref ends with its document or tab, and step {at} changed one: go on with the refs below"
                ),
            )),
            _ => match tokio::time::timeout_at(until, stepped(&step, known.tool, args)).await {
                Ok(result) => result,
                Err(_) => Err(Error::new(
                    Kind::TimedOut,
                    format!("the {} s of a batch ran out", TIME.as_secs()),
                )),
            },
        };
        if on.turn.is_lost()
            && let Err(e) = result
        {
            let why = on.turn.ended().await;
            return Err(broke(e, ran, count, why));
        }
        let now = on.turn.page();
        if ended.is_none() && (now.target() != page.target() || now.ref_epoch() != epoch) {
            ended = Some(n);
        }
        match result {
            Ok(said) => {
                ran += 1;
                out += &format!("{n} {name}");
                if !said.note.is_empty() {
                    out += &format!(" · {}", said.note);
                }
                out.push('\n');
                out += &said.body;
                if !out.ends_with('\n') {
                    out.push('\n');
                }
                if now.dialog().is_some() && n < count {
                    // The rest would only be refused one by one.
                    out += "stopped: a dialog opened\n";
                    failed = true;
                    break;
                }
            }
            Err(e) => {
                out += &format!("{n} {name} · failed: {}\n", e.text);
                failed = true;
                break;
            }
        }
    }
    let note = match (failed, ran) {
        (false, _) => format!("batch: {ran} of {count} steps ran"),
        (true, 0) => format!("batch stopped at step 1 of {count}: no step ran"),
        (true, 1) => format!("batch stopped at step 2 of {count}: step 1 ran"),
        (true, ran) => format!(
            "batch stopped at step {} of {count}: steps 1-{ran} ran",
            ran + 1
        ),
    };
    let page = on.turn.page();
    if page.dialog().is_none() {
        let now = match ended {
            Some(_) => page.snapshot(&SnapshotOptions::default()).await,
            None => page.changes().await,
        };
        out += &now.map_or_else(
            |e| format!("the page could not be read afterwards: {}\n", e.text),
            |now| now.text,
        );
    }
    Ok(Said {
        note,
        body: out,
        failed,
        ..Said::default()
    })
}

/// The error of a batch whose browser went. One that did nothing is run again in another browser, so once a
/// step has run it may not look as if the batch did nothing, whatever the step after it says.
fn broke(e: Error, ran: usize, count: usize, why: Error) -> Error {
    if ran == 0 {
        return e;
    }
    let why = why.text.trim_end_matches('.');
    let text = format!("{why}, after {ran} of {count} steps had run,");
    Error::new(Kind::Ended, text)
}

fn wrong(text: String) -> Error {
    Error::new(Kind::Argument, text)
}

fn checked(n: usize, step: Step) -> Result<(&'static Known, Value)> {
    let bare = step.tool.trim().trim_start_matches("browser_");
    let name = format!("browser_{bare}");
    let known = named(&name).or_else(|| near(bare).and_then(named));
    let known = known.filter(|k| !NOT.contains(&k.tool.name)).ok_or_else(|| {
        wrong(format!(
            "Step {n}: \"{}\" is no step of a batch. A step is a tool that reads or acts on the page: navigate, \
             click, type, fill, press, select, wait, find, read, snapshot, evaluate, tabs and the like.",
            clean(&step.tool, 40)
        ))
    })?;
    let mut args = match step.args {
        Value::Null => json!({}),
        args => args,
    };
    // Every step runs in the batch's browser.
    if let Some(args) = args.as_object_mut() {
        args.remove("session");
    }
    let args = fit(known.tool.name, &known.schema, known.tool.hidden, args)
        .map_err(|e| wrong(format!("Step {n}: {}", e.text)))?;
    Ok((known, args))
}

fn names_refs(args: &Value) -> bool {
    let has = |args: &Value| ["ref", "from", "to"].iter().any(|n| args[*n].is_string());
    has(args) || args["fields"].as_array().is_some_and(|f| f.iter().any(has))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn step(tool: &str, args: Value) -> Result<(&'static Known, Value)> {
        checked(
            2,
            Step {
                tool: tool.into(),
                args,
            },
        )
    }

    #[test]
    fn a_step_is_a_tool_on_the_page() {
        let (known, args) = step("click", json!({"ref": "e1", "session": "s_a"}))
            .ok()
            .unwrap();
        assert_eq!(
            (known.tool.name, &args),
            ("browser_click", &json!({"ref": "e1"}))
        );
        assert!(step("browser_wait", Value::Null).is_ok());
        for (tool, args, why) in [
            ("batch", json!({}), "is no step"),
            ("fly", json!({}), "is no step"),
            ("click", json!({}), "Step 2: browser_click needs `ref`"),
        ] {
            let Err(error) = step(tool, args) else {
                panic!("{tool} is no step")
            };
            assert!(error.text.contains(why), "{}", error.text);
        }
    }

    #[test]
    fn a_batch_whose_browser_went_is_not_run_twice() {
        let stale = || Error::new(Kind::StaleRef, "a ref ends with its document");
        let why = || Error::new(Kind::Ended, "Its browser ended on its own");
        let again = crate::call::did_nothing;
        assert!(again(&broke(stale(), 0, 3, why())));
        let error = broke(stale(), 1, 3, why());
        assert!(!again(&error) && error.kind == Kind::Ended);
        assert_eq!(
            error.text,
            "Its browser ended on its own, after 1 of 3 steps had run,"
        );
    }

    #[test]
    fn a_step_that_names_refs_is_known() {
        for (args, names) in [
            (json!({"ref": "e1"}), true),
            (json!({"from": "e1", "dx": 3}), true),
            (json!({"fields": [{"ref": "e1", "value": "a"}]}), true),
            (json!({"text": "Saved"}), false),
        ] {
            assert_eq!(names_refs(&args), names, "{args}");
        }
    }
}
