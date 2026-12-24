//! What is under a page: scripts of the agent's own, the console, the network.

use std::time::Duration;

use page::{ConsoleLook, Error, Kind, Logged, NetworkLook};
use serde::Deserialize;
use serde_json::json;

use crate::Result;
use crate::call::{On, Said};
use crate::tool::{Tool, on_page};

pub(crate) const TOOLS: &[Tool] = &[
    Tool {
        name: "browser_evaluate",
        title: "Run JavaScript",
        description: "Run JavaScript in the page and answer its value: an expression, statements, or a function, called with \
            ref's element; promises are awaited, a throw is answered. Long answers are cut; offset reads on without running it again.",
        schema: r#"{"type": "object", "properties": {
            "expression": {"type": "string"},
            "ref": {"type": "string", "description": "For a function: el => el.value."},
            "timeout": {"type": "number", "minimum": 0.1, "maximum": 30, "description": "Seconds. Default 10."},
            "maxChars": {"type": "integer", "description": "Default 4000."},
            "offset": {"type": "integer"},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(evaluate),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_console",
        title: "Read the console",
        description: "The page's console messages and uncaught errors since your last call; the first call has them from the start.",
        schema: r#"{"type": "object", "properties": {
            "level": {"enum": ["debug", "log", "info", "warn", "error"], "description": "This and worse."},
            "text": {"type": "string", "description": "Only messages with this."},
            "since": {"type": "integer", "description": "After this number again."},
            "limit": {"type": "integer", "description": "Default 50."},
            {session}}}"#,
        hidden: &["wait"],
        reads: true,
        under_dialog: true,
        run: on_page!(console),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_network",
        title: "Read the requests",
        description: "The page's requests since your last call: method, status, type, size, time, why one failed. id: one with its \
            headers and body.",
        schema: r#"{"type": "object", "properties": {
            "address": {"type": "string", "description": "Only addresses with this."},
            "status": {"type": "string", "description": "404, 4xx, failed, blocked, pending."},
            "type": {"type": "string", "description": "document, script, xhr, fetch, image…"},
            "method": {"type": "string"},
            "id": {"type": "integer", "description": "The number of one."},
            "offset": {"type": "integer", "description": "To read on in its body."},
            "since": {"type": "integer", "description": "After this number again."},
            "limit": {"type": "integer", "description": "Default 50."},
            {session}}}"#,
        hidden: &["wait"],
        reads: true,
        under_dialog: true,
        run: on_page!(network),
        ..Tool::PLAIN
    },
];

fn wrong(text: &str) -> Error {
    Error::new(Kind::Argument, text)
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Evaluate {
    #[serde(default)]
    expression: String,
    r#ref: Option<String>,
    timeout: Option<f64>,
    #[serde(default)]
    max_chars: usize,
    offset: Option<usize>,
}

async fn evaluate(on: &On<'_>, a: Evaluate) -> Result<Said> {
    let done = match (a.expression.trim(), a.offset) {
        ("", None) => {
            return Err(wrong(
                "Give an expression, or an offset to read on in the last answer.",
            ));
        }
        ("", Some(from)) => on.page.evaluated(from, a.max_chars)?,
        (script, from) => {
            let limit = Duration::from_secs_f64(a.timeout.unwrap_or(10.0));
            let r = a.r#ref.as_deref();
            let done = on.page.evaluate(script, r, limit, a.max_chars).await?;
            match from {
                Some(from) if from > 0 => on.page.evaluated(from, a.max_chars)?,
                _ => done,
            }
        }
    };
    let mut said = Said::body(format!("{}\n", done.text));
    if done.threw {
        said.note = "threw".into();
    }
    if let Some(next) = done.next {
        let mut args = json!({"offset": next});
        if a.max_chars > 0 {
            args["maxChars"] = a.max_chars.into();
        }
        said.body += &format!("… cut: browser_evaluate {args} reads on\n");
    }
    Ok(said)
}

/// The lines of a list, and the call for what is left of it.
fn logged(tool: &str, one: &str, l: &Logged, mut again: serde_json::Value) -> Said {
    let mut said = Said::note(match l.lines.len() {
        0 => format!("no {one}s"),
        1 => format!("1 {one}"),
        n => format!("{n} {one}s"),
    });
    for line in &l.lines {
        said.body += line;
        said.body.push('\n');
    }
    if l.missed > 0 {
        said.body += &format!("… {} earlier ones are not kept any more\n", l.missed);
    }
    if l.more > 0 {
        again["since"] = l.next.into();
        if let Some(args) = again.as_object_mut() {
            args.retain(|_, v| !v.is_null());
        }
        said.body += &format!("… {} more: {tool} {again}\n", l.more);
    }
    said
}

#[derive(Deserialize)]
struct Console {
    level: Option<String>,
    text: Option<String>,
    since: Option<usize>,
    #[serde(default)]
    limit: usize,
}

async fn console(on: &On<'_>, a: Console) -> Result<Said> {
    let look = ConsoleLook {
        level: a.level.as_deref().map(str::parse).transpose()?,
        text: a.text.clone(),
        since: a.since,
        limit: a.limit,
    };
    let again = json!({"level": a.level, "text": a.text});
    Ok(logged(
        "browser_console",
        "message",
        &on.page.console(&look),
        again,
    ))
}

#[derive(Deserialize)]
struct Network {
    address: Option<String>,
    status: Option<String>,
    r#type: Option<String>,
    method: Option<String>,
    id: Option<usize>,
    #[serde(default)]
    offset: usize,
    since: Option<usize>,
    #[serde(default)]
    limit: usize,
}

async fn network(on: &On<'_>, a: Network) -> Result<Said> {
    if let Some(id) = a.id {
        let one = on.page.body(id, a.offset, 0).await?;
        let mut said = Said::body(format!("{}\n", one.text.trim_end()));
        if let Some(next) = one.next {
            let args = json!({"id": id, "offset": next});
            said.body += &format!("… cut: browser_network {args} reads on\n");
        }
        return Ok(said);
    }
    let look = NetworkLook {
        address: a.address.clone(),
        status: a.status.as_deref().map(str::parse).transpose()?,
        kind: a.r#type.clone(),
        method: a.method.clone(),
        since: a.since,
        limit: a.limit,
    };
    let again =
        json!({"address": a.address, "status": a.status, "type": a.r#type, "method": a.method});
    Ok(logged(
        "browser_network",
        "request",
        &on.page.requests(&look),
        again,
    ))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_list_says_the_call_that_goes_on() {
        let l = Logged {
            lines: vec!["#4 error 2 s ago · x".into()],
            more: 3,
            next: 4,
            missed: 2,
        };
        let said = logged(
            "browser_console",
            "message",
            &l,
            json!({"level": "error", "text": null}),
        );
        assert_eq!(said.note, "1 message");
        assert_eq!(
            said.body,
            "#4 error 2 s ago · x\n… 2 earlier ones are not kept any more\n\
             … 3 more: browser_console {\"level\":\"error\",\"since\":4}\n"
        );
    }
}
