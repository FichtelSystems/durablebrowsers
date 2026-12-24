//! Keys and chords: `Enter`, `Control+a`, `Shift+Tab`.

use serde_json::{Value, json};

use crate::act::{Act, Acted, Modifier, Need, script};
use crate::error::fail;
use crate::pointer::Before;
use crate::{Kind, Page, Result};

const FOCUS: &str = script!("focusable.js");

/// A key as the browser takes it: its value, its place on the keyboard, the code pages still read as
/// `keyCode`, and the text it types.
#[derive(Clone, Debug, Default, PartialEq)]
pub(crate) struct Key {
    pub(crate) key: String,
    code: String,
    number: u32,
    pub(crate) text: String,
    modifier: Option<Modifier>,
}

impl Key {
    fn new(key: &str, code: &str, number: u32, text: &str) -> Key {
        Key {
            key: key.into(),
            code: code.into(),
            number,
            text: text.into(),
            modifier: None,
        }
    }

    fn of(modifier: Modifier) -> Key {
        let (name, number) = match modifier {
            Modifier::Alt => ("Alt", 18),
            Modifier::Control => ("Control", 17),
            Modifier::Meta => ("Meta", 91),
            Modifier::Shift => ("Shift", 16),
        };
        Key {
            modifier: Some(modifier),
            ..Key::new(name, &format!("{name}Left"), number, "")
        }
    }

    /// Its bit among the modifiers that are held; 0 for any other key.
    pub(crate) fn bit(&self) -> u8 {
        self.modifier.map_or(0, Modifier::bit)
    }

    pub(crate) fn event(&self, kind: &str, modifiers: u8) -> Value {
        let mut event = json!({
            "type": kind,
            "key": self.key,
            "code": self.code,
            "windowsVirtualKeyCode": self.number,
            "nativeVirtualKeyCode": self.number,
            "modifiers": modifiers,
        });
        if kind == "keyDown" {
            event["text"] = self.text.as_str().into();
            event["unmodifiedText"] = self.text.as_str().into();
        }
        event
    }

    /// The key that a name or one character stands for.
    fn named(name: &str) -> Option<Key> {
        if let Ok(modifier) = name.parse::<Modifier>() {
            return Some(Key::of(modifier));
        }
        let small = name.to_ascii_lowercase();
        let plain = |key: &str, number| Some(Key::new(key, key, number, ""));
        match small.as_str() {
            "enter" | "return" => return Some(Key::new("Enter", "Enter", 13, "\r")),
            "space" => return Some(Key::new(" ", "Space", 32, " ")),
            "tab" => return plain("Tab", 9),
            "escape" | "esc" => return plain("Escape", 27),
            "backspace" => return plain("Backspace", 8),
            "delete" | "del" => return plain("Delete", 46),
            "insert" => return plain("Insert", 45),
            "arrowup" | "up" => return plain("ArrowUp", 38),
            "arrowdown" | "down" => return plain("ArrowDown", 40),
            "arrowleft" | "left" => return plain("ArrowLeft", 37),
            "arrowright" | "right" => return plain("ArrowRight", 39),
            "home" => return plain("Home", 36),
            "end" => return plain("End", 35),
            "pageup" => return plain("PageUp", 33),
            "pagedown" => return plain("PageDown", 34),
            _ => {}
        }
        let function = small.strip_prefix('f').and_then(|n| n.parse::<u32>().ok());
        if let Some(n @ 1..=12) = function {
            return plain(&format!("F{n}"), 111 + n);
        }
        let mut chars = name.chars();
        match (chars.next(), chars.next()) {
            (Some(c), None) => Some(Key::character(c)),
            _ => None,
        }
    }

    fn character(c: char) -> Key {
        let upper = c.to_ascii_uppercase();
        // The places of a US keyboard's signs.
        let (code, number) = match c {
            'a'..='z' | 'A'..='Z' => (format!("Key{upper}"), u32::from(upper)),
            '0'..='9' => (format!("Digit{c}"), u32::from(c)),
            '-' => ("Minus".into(), 189),
            '=' => ("Equal".into(), 187),
            '[' => ("BracketLeft".into(), 219),
            ']' => ("BracketRight".into(), 221),
            '\\' => ("Backslash".into(), 220),
            ';' => ("Semicolon".into(), 186),
            '\'' => ("Quote".into(), 222),
            ',' => ("Comma".into(), 188),
            '.' => ("Period".into(), 190),
            '/' => ("Slash".into(), 191),
            '`' => ("Backquote".into(), 192),
            _ => (String::new(), 0),
        };
        let text = c.to_string();
        Key::new(&text, &code, number, &text)
    }

    /// It changes what a field holds, or takes a copy of it, alone or in a chord.
    fn edits(&self) -> bool {
        let one = self.key.chars().count() == 1;
        one || matches!(self.key.as_str(), "Backspace" | "Delete" | "Insert")
    }
}

/// A key with the modifiers that are held while it is pressed.
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Chord {
    modifiers: Vec<Key>,
    key: Key,
}

impl std::fmt::Display for Chord {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        for modifier in &self.modifiers {
            write!(f, "{}+", modifier.key)?;
        }
        f.write_str(match self.key.key.as_str() {
            " " => "Space",
            key => key,
        })
    }
}

/// Whether a text names a key, alone or with modifiers.
pub fn is_chord(text: &str) -> bool {
    Chord::read(text).is_ok()
}

impl Chord {
    /// The errors do not repeat what was given: it may be a password that was meant for a field.
    pub(crate) fn read(text: &str) -> Result<Chord> {
        let text = text.trim();
        if text.is_empty() {
            fail!(
                Argument,
                "key is empty: name a key such as Enter, a or Control+a"
            );
        }
        // The key may be the plus itself.
        let mut parts: Vec<&str> = match text.strip_suffix("++") {
            Some(before) => before.split('+').chain(["+"]).collect(),
            None if text == "+" => vec!["+"],
            None => text.split('+').collect(),
        };
        let last = parts.pop().unwrap_or_default().trim();
        let mut modifiers = Vec::new();
        for part in parts {
            match part.parse::<Modifier>() {
                Ok(modifier) => modifiers.push(Key::of(modifier)),
                Err(_) => fail!(
                    Argument,
                    "that is no chord: it is modifiers and one key, such as Control+Shift+k"
                ),
            }
        }
        let Some(mut key) = Key::named(last) else {
            fail!(
                Argument,
                "there is no such key: name one such as Enter, Tab, Escape, ArrowDown, F5, or one character. browser_type types a text"
            );
        };
        let held = modifiers.iter().fold(0, |bits, m| bits | m.bit());
        let shift = Modifier::Shift.bit();
        if held & shift != 0 && key.key.chars().count() == 1 && key.key != " " {
            key.key = key.key.to_uppercase();
            key.text.clone_from(&key.key);
        }
        // With Control, Alt or Meta a key types nothing.
        if held & !shift != 0 {
            key.text.clear();
        }
        Ok(Chord { modifiers, key })
    }

    fn holds(&self, any_of: &[Modifier]) -> bool {
        let held = self.modifiers.iter().filter_map(|m| m.modifier);
        held.into_iter().any(|m| any_of.contains(&m))
    }

    /// Whether it may change or copy a text, in some field.
    pub(crate) fn may_edit(&self) -> bool {
        self.edits(true, true)
    }

    /// Whether it changes or copies what a field holds: one of several `lines`, or of a `number`.
    pub(crate) fn edits(&self, lines: bool, number: bool) -> bool {
        match self.key.key.as_str() {
            "Enter" => lines,
            "ArrowUp" | "ArrowDown" => number,
            _ => self.key.edits(),
        }
    }

    /// Whether it may copy or cut what is selected.
    pub(crate) fn copies(&self) -> bool {
        self.holds(&[Modifier::Control, Modifier::Meta])
            || matches!(self.key.key.as_str(), "Insert" | "Delete")
    }

    /// Whether it takes the last edit back, or takes that back.
    pub(crate) fn undoes(&self) -> bool {
        match self.key.key.as_str() {
            "z" | "Z" | "y" | "Y" => self.holds(&[Modifier::Control, Modifier::Meta]),
            "Backspace" => self.holds(&[Modifier::Alt]),
            _ => false,
        }
    }

    pub(crate) fn enter() -> Chord {
        Chord {
            modifiers: Vec::new(),
            key: Key::new("Enter", "Enter", 13, "\r"),
        }
    }

    pub(crate) fn backspace() -> Chord {
        Chord {
            modifiers: Vec::new(),
            key: Key::new("Backspace", "Backspace", 8, ""),
        }
    }
}

impl Act {
    /// Presses a chord on the tab, which hands it to the frame that has the focus. False when it opened a
    /// dialog or closed the tab.
    pub(crate) async fn chord(&mut self, chord: &Chord) -> Result<bool> {
        let (page, end) = (self.page.clone(), self.landing());
        let work = async {
            let mut held = 0;
            for modifier in &chord.modifiers {
                held |= modifier.bit();
                self.key_down(modifier, held).await?;
            }
            self.key_down(&chord.key, held | chord.key.bit()).await?;
            self.key_up(held).await?;
            for modifier in chord.modifiers.iter().rev() {
                held &= !modifier.bit();
                self.key_up(held).await?;
            }
            Ok(())
        };
        Act::landed(&page, end, work).await
    }
}

impl Page {
    /// Presses a key or a chord, on an element when one is given, else where the focus is.
    pub async fn press(&self, r: Option<&str>, chord: &str) -> Result<Acted> {
        let chord = Chord::read(chord)?;
        let mut act = Act::begin(self, "browser_press").await?;
        let mut acted = Acted {
            what: chord.to_string(),
            ..Acted::default()
        };
        if let Some(r) = r {
            let spot = act.ready(r, Need::CONTROL, None).await?;
            act.placed(r, &spot)?;
            let what = &spot.element.what;
            let focused = async {
                let Some(takes) = act.world.call_object(&spot.object, FOCUS, &[]).await? else {
                    fail!(
                        Argument,
                        "{r} ({what}) cannot take the focus: press without ref to send the key to the page, or click it with browser_click {{\"ref\":\"{r}\"}}"
                    );
                };
                let session = &takes.session.0;
                session
                    .tell("DOM.focus", json!({"objectId": takes.id}))
                    .await?;
                Ok(())
            };
            let end = act.landing();
            match tokio::time::timeout_at(end, self.unless_dialog(focused)).await {
                Ok(done) => done??,
                Err(_) => fail!(
                    TimedOut,
                    "{r} ({what}) did not take the focus in time: the page's script is busy. Wait with browser_wait, then try again"
                ),
            }
            acted.what = format!("{chord} in {what}");
            acted.again = spot.again;
        }
        act.may_press(&chord).await?;
        let before = Before::of(self);
        if act.chord(&chord).await? {
            if chord.key.edits() {
                act.hold_password().await;
            }
            acted.navigated = before.settled(self, "").await;
        }
        Ok(acted)
    }
}

impl Act {
    /// A key in a password field makes another password of it, which is masked like one that was typed.
    async fn hold_password(&self) {
        let read = async {
            if let Some(field) = self.focused().await? {
                let holds = self.holds(&field.object, false).await?;
                if holds.password {
                    let key = self.page.field_key(field.session(), field.node);
                    self.page.book().hold_keyed(key, &holds.value);
                }
            }
            Result::Ok(())
        };
        let held = tokio::time::timeout_at(self.landing(), self.page.unless_dialog(read)).await;
        match held {
            Ok(Ok(Err(e))) if e.kind != Kind::Ended => {
                tracing::debug!(error = %e, "the field with the focus was not read");
            }
            _ => {}
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_chord_is_read_as_people_write_it() {
        for (text, want) in [
            ("Enter", "Enter"),
            ("enter", "Enter"),
            ("a", "a"),
            ("Control+a", "Control+a"),
            ("ctrl+shift+K", "Control+Shift+K"),
            ("Shift+a", "Shift+A"),
            ("Control++", "Control++"),
            ("+", "+"),
            ("Space", "Space"),
            ("F5", "F5"),
            ("Cmd+Enter", "Meta+Enter"),
            ("ü", "ü"),
        ] {
            assert_eq!(Chord::read(text).unwrap().to_string(), want, "{text}");
        }
        for wrong in ["", "Hyper+a", "a+b", "NoSuchKey", "F13"] {
            assert_eq!(Chord::read(wrong).unwrap_err().kind, Kind::Argument);
        }
    }

    #[test]
    fn a_key_types_only_without_control_alt_and_meta() {
        let key = |text| Chord::read(text).unwrap().key;
        assert_eq!(key("Control+a").text, "");
        assert_eq!(key("Control+a").code, "KeyA");
        assert_eq!(key("Control+a").number, 65);
        assert_eq!(key("Shift+a").text, "A");
        assert_eq!(key("Enter").text, "\r");
        for (name, edits) in [
            ("Backspace", true),
            ("Space", true),
            ("Control+x", true),
            ("ArrowLeft", false),
            ("F5", false),
            ("Shift", false),
        ] {
            assert_eq!(key(name).edits(), edits, "{name}");
        }
    }

    #[test]
    fn a_chord_that_copies_or_undoes_is_known() {
        let chord = |text| Chord::read(text).unwrap();
        for (name, copies, undoes) in [
            ("Control+c", true, false),
            ("Meta+x", true, false),
            ("Control+Insert", true, false),
            ("Shift+Delete", true, false),
            ("c", false, false),
            ("z", false, false),
            ("Control+z", true, true),
            ("Control+Shift+z", true, true),
            ("Meta+y", true, true),
            ("Alt+Backspace", false, true),
            ("Backspace", false, false),
        ] {
            assert_eq!(chord(name).copies(), copies, "{name}");
            assert_eq!(chord(name).undoes(), undoes, "{name}");
            assert!(chord(name).may_edit(), "{name}");
        }
        assert!(!chord("Tab").may_edit() && !chord("Enter").edits(false, true));
        assert!(chord("ArrowUp").edits(false, true) && !chord("ArrowUp").edits(true, false));
    }
}
