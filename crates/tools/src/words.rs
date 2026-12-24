//! What a call does in a person's words, for the window and the History: `Click button "Sign in"`. Never what
//! is typed: it may be somebody's password.

use page::{Page, Way, bare, clean, is_chord};
use serde_json::Value;

use crate::fit::is_ref;

const LONG: usize = 120;

/// `page` names the elements the refs stand for.
pub(crate) fn words(tool: &str, args: &Value, page: Option<&Page>) -> String {
    let element = |r: &Value| -> Option<String> {
        let r = r.as_str()?;
        match page.and_then(|page| page.names(r)) {
            Some(known) => Some(clean(&known, LONG)),
            None => is_ref(r).then(|| r.to_string()),
        }
    };
    let on = |name: &str| element(&args[name]);
    let text = |name: &str| {
        let text = clean(args[name].as_str()?, LONG);
        (!text.is_empty()).then_some(text)
    };
    let with = |act: &str, link: &str, on: Option<String>| match on {
        Some(element) => format!("{act}{link} {element}"),
        None => act.to_string(),
    };
    let quoted = |act: &str, what: Option<String>, or: &str| match what {
        Some(what) => format!("{act} \"{what}\""),
        None => or.to_string(),
    };
    let address = || {
        let url = clean(&without_login(args["url"].as_str()?), LONG);
        (!url.is_empty()).then_some(url)
    };
    let open = |or: &str| match address() {
        Some(url) => format!("Open {url}"),
        None => format!("Open {or}"),
    };
    match tool.strip_prefix("browser_").unwrap_or(tool) {
        "navigate" => match args["url"].as_str().map(str::parse::<Way>) {
            Some(Ok(Way::Back)) => "Go back".into(),
            Some(Ok(Way::Forward)) => "Go forward".into(),
            Some(Ok(Way::Reload)) => "Load the page again".into(),
            _ => open("a page"),
        },
        "open" => match (address(), text("profile")) {
            (None, Some(profile)) => format!("Open a browser with the logins of {profile}"),
            _ => open("a browser"),
        },
        "close" => "Close the browser".into(),
        "snapshot" => with("Read the page", ":", on("ref")),
        "read" => "Read the text".into(),
        "find" => quoted(
            "Find",
            text("text").or_else(|| text("role")),
            "Find something",
        ),
        "screenshot" => with("Take a picture", " of", on("ref")),
        "click" => {
            let act = match (args["double"] == true, args["button"].as_str()) {
                (true, _) => "Double-click",
                (_, Some("right")) => "Right-click",
                _ => "Click",
            };
            with(act, "", on("ref"))
        }
        "hover" => with("Hover", " over", on("ref")),
        "type" => with("Type", " into", on("ref")),
        "select" => with("Choose", " in", on("ref")),
        "upload" => with("Upload a file", " to", on("ref")),
        "scroll" => match (on("ref"), text("direction")) {
            (Some(element), _) => format!("Scroll to {element}"),
            (None, Some(direction)) => format!("Scroll {direction}"),
            _ => "Scroll".into(),
        },
        "press" => match text("key") {
            // One letter may be a part of what is typed, and what is no key may be all of it.
            Some(key) if key.chars().count() > 1 && is_chord(&key) => {
                with(&format!("Press {key}"), " in", on("ref"))
            }
            _ => with("Press a key", " in", on("ref")),
        },
        "drag" => match (on("from"), on("to")) {
            (Some(from), Some(to)) => format!("Drag {from} to {to}"),
            (from, _) => with("Drag", "", from),
        },
        "fill" => {
            let fields = args["fields"].as_array().map_or(&[][..], Vec::as_slice);
            let names: Vec<_> = fields.iter().filter_map(|f| element(&f["ref"])).collect();
            match names.len() {
                0 => "Fill a form".into(),
                1 => format!("Fill {}", names[0]),
                n => clean(&format!("Fill {n} fields: {}", names.join(", ")), 3 * LONG),
            }
        }
        "fill_secret" => match text("secret") {
            Some(name) => with(&format!("Fill the secret {name}"), " into", on("ref")),
            None => with("Fill a secret", " into", on("ref")),
        },
        "wait" => {
            let one = |name: &str| match &args[name] {
                Value::Array(texts) => texts.first()?.as_str().map(|t| clean(t, LONG)),
                _ => text(name),
            };
            match (one("text"), one("gone"), &args["time"]) {
                (Some(text), ..) => format!("Wait for \"{text}\""),
                (_, Some(gone), _) => format!("Wait until \"{gone}\" is gone"),
                (.., Value::Number(time)) => format!("Wait {time} s"),
                _ => match text("address") {
                    Some(address) => format!("Wait for the address {address}"),
                    None => "Wait".into(),
                },
            }
        }
        "evaluate" => "Run a script".into(),
        "console" => "Read the console".into(),
        "network" => "Read the requests".into(),
        "cookies" => match args["action"].as_str() {
            Some("set") => "Set cookies".into(),
            Some("clear") => "Clear cookies".into(),
            _ => "Read the cookies".into(),
        },
        "state" => match args["action"].as_str() {
            Some("import") => "Bring in logins".into(),
            _ => "Take the logins along".into(),
        },
        "dialog" => match args["accept"].as_bool() {
            Some(false) => "Dismiss a dialog".into(),
            _ => "Answer a dialog".into(),
        },
        "downloads" => "Look at the downloads".into(),
        "tabs" => match args["action"].as_str() {
            Some("open") => open("a tab"),
            Some("select") => "Change to another tab".into(),
            Some("close") => "Close a tab".into(),
            _ => "Look at the tabs".into(),
        },
        "viewport" => match (text("device"), &args["viewport"]) {
            (Some(device), _) => format!("Show the page as on {device}"),
            (None, Value::Null) => "Read the size of the page".into(),
            _ => "Change the size of the page".into(),
        },
        "transcript" => "Read what is said in the video".into(),
        "pdf" => "Read the PDF".into(),
        "render" => "Show files as a page".into(),
        "animation" => with("Watch the animation", " of", on("ref")),
        "watch" => "Watch the page for a while".into(),
        "batch" => {
            let steps = args["steps"].as_array().map_or(0, Vec::len);
            format!("Run {steps} steps")
        }
        "profiles" => match (args["action"].as_str(), text("name")) {
            (Some("copy"), Some(name)) => format!("Copy the profile {name}"),
            (Some("delete"), Some(name)) => format!("Delete the profile {name}"),
            _ => "Look at the profiles".into(),
        },
        other => other.replace('_', " "),
    }
}

/// An address as it was written, also without its scheme: `me:pw@host/x`.
fn without_login(url: &str) -> String {
    let url = url.trim();
    if url.contains("//") {
        return bare(url);
    }
    // A password may have any character: what looks like one goes up to its end.
    let start = url.rfind('@').filter(|at| url[..*at].contains(':'));
    let start = start.map_or(0, |at| at + 1);
    url[start..].to_string()
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    #[test]
    fn a_call_is_said_in_words_and_never_what_is_typed() {
        for (tool, args, said) in [
            (
                "browser_navigate",
                json!({"url": "https://me:pw@a.example/x"}),
                "Open https://a.example/x",
            ),
            ("browser_navigate", json!({"url": "back"}), "Go back"),
            ("browser_open", json!({}), "Open a browser"),
            (
                "browser_open",
                json!({"profile": "shop"}),
                "Open a browser with the logins of shop",
            ),
            (
                "browser_type",
                json!({"ref": "e1", "text": "hunter2"}),
                "Type into e1",
            ),
            (
                "browser_press",
                json!({"key": "Control+a"}),
                "Press Control+a",
            ),
            ("browser_press", json!({"key": "x"}), "Press a key"),
            ("browser_press", json!({"key": "hunter2"}), "Press a key"),
            (
                "browser_navigate",
                json!({"url": "me:p/w@host.example/x"}),
                "Open host.example/x",
            ),
            (
                "browser_navigate",
                json!({"url": "me:hunter2@host.example/x"}),
                "Open host.example/x",
            ),
            (
                "browser_navigate",
                json!({"url": format!("https://me:{}@host.example/x", "t".repeat(200))}),
                "Open https://host.example/x",
            ),
            (
                "browser_wait",
                json!({"text": ["Saved", "Failed"]}),
                "Wait for \"Saved\"",
            ),
            ("browser_wait", json!({"time": 2.5}), "Wait 2.5 s"),
            (
                "browser_viewport",
                json!({"device": "iPhone 15"}),
                "Show the page as on iPhone 15",
            ),
            ("browser_batch", json!({"steps": [{}, {}]}), "Run 2 steps"),
            ("browser_find", json!({"text": "a\nb"}), "Find \"a b\""),
        ] {
            assert_eq!(words(tool, &args, None), said, "{tool} {args}");
        }
    }

    #[test]
    fn every_tool_has_words_of_its_own() {
        for tool in crate::tool::all() {
            let bare = tool.name.trim_start_matches("browser_").replace('_', " ");
            assert_ne!(words(tool.name, &json!({}), None), bare, "{}", tool.name);
        }
    }
}
