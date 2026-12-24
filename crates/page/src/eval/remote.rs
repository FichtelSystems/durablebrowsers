//! A value and an error of a page, as Chrome describes them.

use serde::Deserialize;
use serde_json::Value;

use crate::secret::Book;
use crate::{bare, clean};

/// The script that says what a value is: called on it with how, and how many characters are kept.
pub(crate) const SHOW: &str = include_str!("show.js");
/// How many characters of an address are shown.
pub(crate) const ADDRESS: usize = 300;

/// What [`SHOW`] answers.
#[derive(Deserialize)]
pub(crate) struct Shown {
    pub(crate) text: String,
    pub(crate) length: usize,
}

#[derive(Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(crate) struct Remote {
    pub(crate) r#type: String,
    pub(crate) subtype: String,
    pub(crate) class_name: String,
    pub(crate) description: String,
    pub(crate) value: Option<Value>,
    pub(crate) unserializable_value: String,
    pub(crate) object_id: Option<String>,
    preview: Option<Preview>,
}

#[derive(Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Preview {
    overflow: bool,
    properties: Vec<Property>,
    /// Of a Map or a Set.
    entries: Vec<serde::de::IgnoredAny>,
}

#[derive(Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Property {
    name: String,
    r#type: String,
    subtype: String,
    value: String,
}

impl Remote {
    /// How a line shows it: a string as it is, an object by what Chrome sent along of it.
    pub(crate) fn text(&self) -> String {
        if let Some(value) = &self.value {
            return match value {
                Value::String(text) => text.clone(),
                Value::Null => "null".into(),
                other => other.to_string(),
            };
        }
        if !self.unserializable_value.is_empty() {
            return self.unserializable_value.clone();
        }
        if self.r#type == "undefined" {
            return self.r#type.clone();
        }
        if self.subtype == "error" {
            let (message, places) = stack(&self.description);
            return match places.first() {
                Some(place) if place.address != ANONYMOUS => {
                    format!("{message} (at {})", place.line_text())
                }
                _ => message,
            };
        }
        let array = self.subtype == "array";
        let Some(preview) = self.preview.as_ref().filter(|p| !p.properties.is_empty()) else {
            return match self.description.as_str() {
                "Object" => "{}".into(),
                "Array(0)" => "[]".into(),
                "" => self.r#type.clone(),
                known => clean(known, 200),
            };
        };
        let mut parts: Vec<String> = preview
            .properties
            .iter()
            .map(|p| {
                let value = if p.r#type == "string" {
                    Value::from(p.value.as_str()).to_string()
                } else {
                    p.value.clone()
                };
                if array {
                    value
                } else {
                    format!("{}: {value}", p.name)
                }
            })
            .collect();
        if preview.overflow {
            parts.push("…".into());
        }
        let parts = parts.join(", ");
        if array {
            return format!("[{parts}]");
        }
        match self.class_name.as_str() {
            "" | "Object" => format!("{{{parts}}}"),
            name => format!("{name} {{{parts}}}"),
        }
    }

    /// Whether [`text`](Remote::text) leaves out what a reader would want: objects in it, or half of it.
    pub(crate) fn is_partial(&self) -> bool {
        if self.r#type != "object" || self.object_id.is_none() || self.subtype == "error" {
            return false;
        }
        self.preview.as_ref().is_none_or(|p| {
            p.overflow
                || !p.entries.is_empty()
                || matches!(self.subtype.as_str(), "node" | "map" | "set" | "date")
                || p.properties
                    .iter()
                    .any(|p| (p.r#type == "object" && p.subtype != "null") || p.value.contains('…'))
        })
    }
}

/// An error that a script threw.
#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(crate) struct Thrown {
    pub(crate) exception_id: i64,
    /// `Uncaught` or `Uncaught (in promise)`.
    pub(crate) text: String,
    pub(crate) url: String,
    pub(crate) line_number: usize,
    pub(crate) script_id: Option<String>,
    pub(crate) stack_trace: Option<Trace>,
    pub(crate) exception: Option<Remote>,
}

#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(crate) struct Trace {
    pub(crate) call_frames: Vec<CallFrame>,
}

#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(crate) struct CallFrame {
    pub(crate) url: String,
    /// From 0.
    pub(crate) line_number: usize,
}

impl Thrown {
    /// Its name and message, and the places of its stack.
    pub(crate) fn read(&self) -> (String, Vec<Place>) {
        match &self.exception {
            Some(error) if error.subtype == "error" => stack(&error.description),
            Some(other) => (other.text(), vec![]),
            None => (self.text.clone(), vec![]),
        }
    }
}

/// How a stack names code that is in no file: an agent's script.
pub(crate) const ANONYMOUS: &str = "<anonymous>";

/// One line of a stack.
#[derive(Debug, PartialEq)]
pub(crate) struct Place {
    pub(crate) function: String,
    pub(crate) address: String,
    /// From 1.
    pub(crate) line: usize,
}

impl Place {
    /// `load, http://localhost:3000/app.js:12`.
    pub(crate) fn line_text(&self) -> String {
        let address = clean(&bare(&self.address), ADDRESS);
        if self.function.is_empty() {
            format!("{address}:{}", self.line)
        } else {
            format!("{}, {address}:{}", clean(&self.function, 60), self.line)
        }
    }
}

/// Splits an error's text into its message and the places under it.
pub(crate) fn stack(description: &str) -> (String, Vec<Place>) {
    let mut message = vec![];
    let mut places = vec![];
    for line in description.lines() {
        match line.trim_start().strip_prefix("at ") {
            Some(at) if line.starts_with("    ") => places.extend(place(at)),
            _ if places.is_empty() => message.push(line),
            _ => {}
        }
    }
    (message.join(" ").trim().to_string(), places)
}

fn place(at: &str) -> Option<Place> {
    let (function, address) = match at.strip_suffix(')').and_then(|at| at.split_once(" (")) {
        Some((function, address)) => (function, address),
        None => ("", at.strip_prefix("async ").unwrap_or(at)),
    };
    let (address, _column) = address.rsplit_once(':')?;
    let (address, line) = address.rsplit_once(':')?;
    let function = function.rsplit('.').next().unwrap_or_default();
    Some(Place {
        function: if function == ANONYMOUS { "" } else { function }.to_string(),
        address: address.to_string(),
        line: line.parse().ok()?,
    })
}

/// A text of the page without what must not be shown, on one line and cut.
pub(crate) fn line(book: &Book, text: &str, max: usize) -> String {
    book.line(text, max)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn a_stack_is_a_message_and_places() {
        let (message, places) = stack(
            "TypeError: a is null\nsecond line\n    at Shop.load (https://u:p@shop.example/app.js?v=1:12:5)\n    at JSON.parse (<anonymous>)\n    at <anonymous>:3:7\n    at async https://shop.example/b.js:4:1",
        );
        assert_eq!(message, "TypeError: a is null second line");
        let lines: Vec<String> = places.iter().map(Place::line_text).collect();
        assert_eq!(
            lines,
            [
                "load, https://shop.example/app.js?v=1:12",
                "<anonymous>:3",
                "https://shop.example/b.js:4",
            ]
        );
    }

    #[test]
    fn a_value_is_readable_from_what_chrome_sends() {
        let text = |value: Value| {
            let remote: Remote = serde_json::from_value(value).unwrap();
            (remote.text(), remote.is_partial())
        };
        let shown = |s: &str| (s.to_string(), false);
        assert_eq!(
            text(json!({"type": "string", "value": "a b"})),
            shown("a b")
        );
        assert_eq!(text(json!({"type": "number", "value": 3})), shown("3"));
        assert_eq!(
            text(json!({"type": "number", "unserializableValue": "NaN"})),
            shown("NaN")
        );
        assert_eq!(text(json!({"type": "undefined"})), shown("undefined"));
        let object = json!({"type": "object", "className": "Object", "description": "Object", "objectId": "1",
            "preview": {"overflow": false, "properties": [
                {"name": "n", "type": "number", "value": "1"}, {"name": "name", "type": "string", "value": "go"}]}});
        assert_eq!(text(object), shown(r#"{n: 1, name: "go"}"#));
        let array = json!({"type": "object", "subtype": "array", "className": "Array", "description": "Array(9)", "objectId": "1",
            "preview": {"overflow": true, "properties": [{"name": "0", "type": "object", "value": "Object"}]}});
        assert_eq!(text(array), ("[Object, …]".to_string(), true));
        let error = json!({"type": "object", "subtype": "error", "objectId": "1",
            "description": "Error: x\n    at f (http://a.example/a.js:2:3)"});
        assert_eq!(
            text(error),
            shown("Error: x (at f, http://a.example/a.js:2)")
        );
    }
}
