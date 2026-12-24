//! What a step of 1.x says in the History. It kept its arguments as `name=value` words, with every value
//! that could be somebody's text masked, and the elements it acted on.

use serde::Deserialize;

const MASKED: &str = "••••";

#[derive(Deserialize)]
pub(crate) struct Element {
    #[serde(default)]
    line: String,
    locator: Option<Locator>,
    #[serde(rename = "box")]
    area: Option<Area>,
}

#[derive(Deserialize)]
struct Locator {
    #[serde(default)]
    role: String,
    #[serde(default)]
    name: String,
}

#[derive(Deserialize)]
struct Area {
    x: f64,
    y: f64,
    width: f64,
    height: f64,
}

pub(crate) fn elements(json: &str) -> Vec<Element> {
    serde_json::from_str(json).unwrap_or_default()
}

pub(crate) fn area(elements: &[Element]) -> Option<[f64; 4]> {
    let area = elements.first()?.area.as_ref()?;
    Some([area.x, area.y, area.width, area.height])
}

impl Element {
    /// `button "Sign in"`, "" when 1.x could not read it.
    fn said(&self) -> String {
        match &self.locator {
            Some(l) if l.name.is_empty() => l.role.clone(),
            Some(l) => format!("{} \"{}\"", l.role, l.name),
            None => {
                let line = self.line.as_str();
                let end = line.find(" [ref=").unwrap_or(line.len());
                line[..end].to_owned()
            }
        }
    }
}

/// The value of an argument, `None` when it is not there or masked.
fn arg<'a>(args: &'a str, name: &str) -> Option<&'a str> {
    let mut from = 0;
    let start = loop {
        let at = from + args[from..].find(name)?;
        let end = at + name.len();
        if (at == 0 || args[..at].ends_with(' ')) && args[end..].starts_with('=') {
            break end + 1;
        }
        from = end;
    };
    // A value may have spaces, so it goes on until the next word with a '='.
    let value = &args[start..];
    let end = value
        .match_indices(' ')
        .map(|(i, _)| i)
        .find(|i| {
            let word = value[i + 1..].split(' ').next().unwrap_or_default();
            word.contains('=')
        })
        .unwrap_or(value.len());
    let value = &value[..end];
    (!value.is_empty() && !value.contains(MASKED) && value != "?").then_some(value)
}

pub(crate) fn text(tool: &str, args: &str, elements: &[Element], url: &str) -> String {
    let on: Vec<String> = elements
        .iter()
        .map(Element::said)
        .filter(|s| !s.is_empty())
        .collect();
    let first = on.first().map(String::as_str);
    let with = |act: &str, link: &str| match first {
        Some(element) => format!("{act}{link} {element}"),
        None => act.to_owned(),
    };
    let address = Some(url)
        .filter(|u| !u.is_empty())
        .or_else(|| arg(args, "url"));
    let open = |what: &str| match address {
        Some(address) => format!("Open {address}"),
        None => format!("Open {what}"),
    };
    match tool.strip_prefix("browser_").unwrap_or(tool) {
        "navigate" => open("a page"),
        "open" => open("a browser"),
        "click" => with("Click", ""),
        "hover" => with("Hover", " over"),
        "type" => with("Type", " into"),
        "select" => with("Choose", " in"),
        "upload" => with("Upload a file", " to"),
        "scroll" => with("Scroll", " to"),
        "animation" => with("Watch the animation", " of"),
        "evaluate" => "Run a script".into(),
        "dialog" => "Answer a dialog".into(),
        "fill" => match on.len() {
            0 | 1 => with("Fill", ""),
            n => format!("Fill {n} fields: {}", on.join(", ")),
        },
        "fill_secret" => match arg(args, "secret") {
            Some(name) => with(&format!("Fill the secret {name}"), " into"),
            None => with("Fill a secret", " into"),
        },
        "press" => match arg(args, "key") {
            Some(key) => with(&format!("Press {key}"), " in"),
            None => with("Press a key", " in"),
        },
        "drag" => match on.as_slice() {
            [from, to, ..] => format!("Drag {from} to {to}"),
            _ => with("Drag", ""),
        },
        "tabs" => match arg(args, "action") {
            Some("open") => open("a tab"),
            Some("select") => "Change to another tab".into(),
            Some("close") => "Close a tab".into(),
            _ => "Look at the tabs".into(),
        },
        "viewport" => match arg(args, "device") {
            Some(device) => format!("Show the page as on {device}"),
            None => "Change the size of the page".into(),
        },
        other => other.replace('_', " "),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const BUTTON: &str = r#"[{"ref":"e5","line":"button \"Sign in\" [disabled] [ref=e5]",
        "locator":{"v":1,"role":"button","name":"Sign in","nth":1,"of":1},
        "box":{"x":1.5,"y":2,"width":30,"height":10}}]"#;
    const TWO: &str = r#"[{"ref":"e1","line":"textbox \"Name\" [ref=e1]"},
        {"ref":"e2","locator":{"role":"textbox","name":""}}]"#;

    #[test]
    fn a_step_says_what_the_agent_did() {
        let url = "https://git.example/";
        for (tool, args, on, url, said) in [
            (
                "browser_click",
                "ref=e5",
                BUTTON,
                url,
                r#"Click button "Sign in""#,
            ),
            ("browser_click", "ref=e5", "", url, "Click"),
            (
                "browser_navigate",
                "url=https://git.example",
                "",
                url,
                "Open https://git.example/",
            ),
            (
                "browser_navigate",
                "url=https://git.example",
                "",
                "",
                "Open https://git.example",
            ),
            ("browser_navigate", "url=?", "", "", "Open a page"),
            (
                "browser_type",
                "ref=e1 submit=true text=••••",
                TWO,
                url,
                r#"Type into textbox "Name""#,
            ),
            (
                "browser_fill",
                "fields=••••",
                TWO,
                url,
                r#"Fill 2 fields: textbox "Name", textbox"#,
            ),
            (
                "browser_drag",
                "from=•••• to=••••",
                TWO,
                url,
                r#"Drag textbox "Name" to textbox"#,
            ),
            (
                "browser_press",
                "key=Control+a session=s_a",
                "",
                url,
                "Press Control+a",
            ),
            ("browser_press", "key=••••", "", url, "Press a key"),
            (
                "browser_viewport",
                "device=iPhone 15 session=s_a",
                "",
                url,
                "Show the page as on iPhone 15",
            ),
            (
                "browser_fill_secret",
                "ref=e5 secret=shop",
                BUTTON,
                url,
                r#"Fill the secret shop into button "Sign in""#,
            ),
            (
                "browser_tabs",
                "action=select tab=t2",
                "",
                url,
                "Change to another tab",
            ),
            ("browser_some_thing", "", "not json", url, "some thing"),
        ] {
            assert_eq!(text(tool, args, &elements(on), url), said, "{tool} {args}");
        }
        assert_eq!(area(&elements(BUTTON)), Some([1.5, 2.0, 30.0, 10.0]));
        assert_eq!(area(&elements(TWO)), None);
    }
}
