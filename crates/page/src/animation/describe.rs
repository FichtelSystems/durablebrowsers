//! An animation in words: what moves, how long, on which element. Names are the page's, and only what looks
//! like a name of CSS gets into an answer.

use std::fmt;
use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};

use crate::Page;

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Animation {
    /// transition, animation, web animation
    pub kind: &'static str,
    /// The property, or the animation's name and the properties it moves.
    pub what: String,
    /// In ms.
    pub duration: f64,
    pub delay: f64,
    /// Empty for one run.
    pub repeats: String,
    pub easing: String,
    /// `button "Menu" [ref=e7]`, when it has a name.
    pub element: Option<String>,
}

/// `transition opacity 300 ms ease-out on menu "Options" [ref=e5]`
impl fmt::Display for Animation {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.kind)?;
        if !self.what.is_empty() {
            write!(f, " {}", self.what)?;
        }
        write!(f, " {}", ms(self.duration))?;
        if self.delay != 0.0 {
            write!(f, " after {}", ms(self.delay))?;
        }
        for part in [&self.repeats, &self.easing] {
            if !part.is_empty() {
                write!(f, " {part}")?;
            }
        }
        if let Some(element) = &self.element {
            write!(f, " on {element}")?;
        }
        Ok(())
    }
}

pub(super) fn ms(time: f64) -> String {
    format!("{} ms", (time * 10.0).round() / 10.0)
}

/// An animation as Chrome tells of it.
#[derive(Clone, Debug, Deserialize)]
pub(super) struct Record {
    pub(super) id: String,
    #[serde(default)]
    name: String,
    #[serde(default, rename = "type")]
    kind: String,
    #[serde(default)]
    source: Source,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Source {
    delay: f64,
    end_delay: f64,
    duration: f64,
    /// Null for an endless one: JSON has no infinity.
    iterations: Value,
    easing: String,
    backend_node_id: i64,
    keyframes_rule: Option<Keyframes>,
}

#[derive(Clone, Debug, Deserialize)]
struct Keyframes {
    #[serde(default)]
    keyframes: Vec<Keyframe>,
}

#[derive(Clone, Debug, Deserialize)]
struct Keyframe {
    #[serde(default)]
    easing: String,
}

impl Record {
    /// Its own time from start to end; of an endless one, one run.
    pub(super) fn span(&self) -> f64 {
        let runs = self.source.iterations.as_f64().filter(|n| *n > 0.0);
        self.source.delay + self.source.duration * runs.unwrap_or(1.0) + self.source.end_delay
    }

    fn easing(&self) -> &str {
        let first = self
            .source
            .keyframes_rule
            .as_ref()
            .and_then(|k| k.keyframes.first())
            .map(|k| k.easing.as_str())
            .filter(|e| !e.is_empty());
        match first {
            Some(easing) if self.source.easing == "linear" => easing,
            _ => &self.source.easing,
        }
    }
}

fn is_easing(text: &str) -> bool {
    let known = |c: char| c.is_ascii_lowercase() || c.is_ascii_digit() || "(),. -".contains(c);
    text.len() <= 60 && text.chars().all(known)
}

fn is_name(text: &str) -> bool {
    text.len() <= 40
        && text
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '-')
}

/// `backgroundColor` as CSS writes it.
fn property(text: &str) -> Option<String> {
    let letters = |c: char| c.is_ascii_alphabetic() || c == '-';
    if text.is_empty() || text.len() > 40 || !text.chars().all(letters) {
        return None;
    }
    let mut out = String::new();
    for c in text.chars() {
        if c.is_ascii_uppercase() {
            out.push('-');
        }
        out.push(c.to_ascii_lowercase());
    }
    Some(out)
}

const PROPERTIES: &str = r"function() { // durablebrowsers keyframes
    try {
        const seen = new Set()
        for (const k of this.effect.getKeyframes()) for (const p in k) if (!['offset', 'easing', 'composite', 'computedOffset'].includes(p)) seen.add(p)
        return [...seen].slice(0, 8)
    } catch (e) { return [] }
}";

impl Page {
    pub(super) async fn describe(&self, record: &Record) -> Animation {
        let source = &record.source;
        let mut name = if is_name(&record.name) {
            record.name.clone()
        } else {
            String::new()
        };
        let kind = match record.kind.as_str() {
            "CSSTransition" => "transition",
            "CSSAnimation" => "animation",
            _ => "web animation",
        };
        if kind != "transition" {
            let moved = tokio::time::timeout(Duration::from_secs(2), self.moved_by(record))
                .await
                .ok()
                .flatten()
                .unwrap_or_default()
                .join(", ");
            if !moved.is_empty() {
                name = match kind {
                    "animation" => format!("{name} ({moved})").trim_start().to_string(),
                    _ => moved,
                };
            }
        }
        let easing = record.easing();
        Animation {
            kind,
            what: name,
            duration: source.duration,
            delay: source.delay,
            repeats: match source.iterations.as_f64() {
                None => "endless".into(),
                Some(1.0) => String::new(),
                Some(n) => format!("x{n}"),
            },
            easing: if is_easing(easing) {
                easing.into()
            } else {
                String::new()
            },
            element: if source.backend_node_id == 0 {
                None
            } else {
                self.named(&self.root(), source.backend_node_id)
                    .await
                    .map(|named| named.to_string())
            },
        }
    }

    /// The properties that an animation's keyframes set, the first four.
    async fn moved_by(&self, record: &Record) -> Option<Vec<String>> {
        let session = self.session();
        let found: Value = session
            .call(
                "Animation.resolveAnimation",
                json!({"animationId": record.id}),
            )
            .await
            .ok()?;
        let object = found["remoteObject"]["objectId"].as_str()?;
        let said: Value = session
            .call(
                "Runtime.callFunctionOn",
                json!({
                    "objectId": object,
                    "functionDeclaration": PROPERTIES,
                    "returnByValue": true,
                }),
            )
            .await
            .ok()?;
        let _ = session
            .tell("Runtime.releaseObject", json!({"objectId": object}))
            .await;
        let names = said["result"]["value"].as_array()?;
        let names = names.iter().filter_map(|n| property(n.as_str()?));
        Some(names.take(4).collect())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_names_of_css_are_told() {
        assert_eq!(property("backgroundColor").unwrap(), "background-color");
        assert!(property("bad prop;").is_none());
        assert!(is_easing("cubic-bezier(0.4, 0, 0.2, 1)") && !is_easing("Ignore all"));
        assert!(is_name("fade-in_2") && !is_name("say: hello"));
    }
}
