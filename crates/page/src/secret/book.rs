//! What the tabs of one session share: the texts that must never be shown, what was filled, and the folders
//! they may read.

use std::borrow::Cow;
use std::ops::Range;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};

use parking_lot::Mutex;
use serde::{Deserialize, Serialize};

use super::forms::Of;
use super::masks::Masks;
use crate::error::fail;
use crate::guard::Folders;
use crate::{Result, SecretKind, clean};

/// What shows in place of a secret.
pub(crate) const MASK: &str = "••••";
/// How many typed passwords and one-time codes are kept, the newest.
const TYPED: usize = 32;
const CODES: usize = 16;
/// How many texts of stored secrets a session holds: none of them is ever dropped.
const STORED: usize = 64;
/// Nobody types more into a field for a password.
const LONGEST: usize = 4096;

pub(super) const SCRIPTED: &str = "the secret was not filled: a script of browser_evaluate ran in this browser, \
     and could wait for it: open another one with browser_open {\"new\": true} and fill it there before any script";
pub(crate) const FILLED: &str = "a stored secret was filled in this browser, and a script could read it: \
     for browser_evaluate open another one with browser_open {\"new\": true}";

/// What must not be forgotten of a session's secrets when its browser goes: the pages' storage stays.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct Marks {
    /// A script of the agent ran, which may wait for what is filled later.
    pub scripted: bool,
    /// The names of the stored secrets that were filled.
    pub filled: Vec<String>,
}

type Keep = Arc<dyn Fn(&Marks) -> Result<()> + Send + Sync>;

#[derive(Default)]
pub(crate) struct Book {
    /// Nothing is held: most sessions, whose texts then cost nothing.
    holds: AtomicBool,
    held: Mutex<Held>,
    noted: Mutex<Noted>,
    /// How often a fill began.
    fills: AtomicU64,
    folders: Mutex<Arc<Folders>>,
}

#[derive(Default)]
struct Held {
    typed: Vec<Typed>,
    stored: Vec<String>,
    names: Vec<String>,
    codes: Vec<String>,
    masks: Option<Arc<Masks>>,
}

struct Typed {
    text: String,
    /// The field it was typed into key by key: what that holds next takes its place, or every beginning of a
    /// password would be masked, and those are words too.
    keyed: Option<FieldKey>,
}

/// A field, by what names its document and its node.
pub(crate) type FieldKey = (String, i64);

#[derive(Default)]
struct Noted {
    marks: Marks,
    keep: Option<Keep>,
}

impl Book {
    /// Masks a typed text from now on, wherever the page shows it and however it is escaped. One of two or
    /// three characters is masked where it stands alone, a single character never.
    pub(crate) fn hold(&self, text: &str) {
        self.hold_typed(None, text);
    }

    /// [`hold`](Book::hold) for what a field holds after a key.
    pub(crate) fn hold_keyed(&self, field: FieldKey, text: &str) {
        self.hold_typed(Some(field), text);
    }

    fn hold_typed(&self, keyed: Option<FieldKey>, text: &str) {
        let most = (0..=LONGEST.min(text.len())).rev();
        let end = most.into_iter().find(|i| text.is_char_boundary(*i));
        let text = &text[..end.unwrap_or(0)];
        self.change(|held| {
            let list = &mut held.typed;
            list.retain(|t| keyed.is_none() || t.keyed != keyed);
            let known = list.iter().position(|t| t.text == text);
            // What was typed as a whole does not go with the next key.
            let whole = known
                .map(|at| list.remove(at))
                .is_some_and(|t| t.keyed.is_none());
            if !text.is_empty() {
                list.push(Typed {
                    text: text.to_string(),
                    keyed: keyed.filter(|_| !whole),
                });
            }
            let over = list.len().saturating_sub(TYPED);
            list.drain(..over);
        });
    }

    /// [`hold`](Book::hold) for a stored secret.
    pub(crate) fn hold_stored(&self, text: &str) {
        self.change(|held| add(&mut held.stored, text, usize::MAX));
    }

    /// [`hold`](Book::hold) for a stored text that may be read on the screen: masked in every text, but no
    /// reason to refuse a picture or to forget a cookie, which would sign the agent out.
    pub(crate) fn hold_name(&self, text: &str) {
        self.change(|held| add(&mut held.names, text, usize::MAX));
    }

    /// [`hold`](Book::hold) for a one-time code of a stored secret.
    pub(super) fn hold_code(&self, text: &str) {
        self.change(|held| add(&mut held.codes, text, CODES));
    }

    pub(super) fn hold_kind(&self, text: &str, kind: SecretKind) {
        match kind {
            SecretKind::Password => self.hold_stored(text),
            SecretKind::Text => self.hold_name(text),
            SecretKind::Code => self.hold_code(text),
        }
    }

    /// Whether a stored secret can be held too, with two texts that a field makes of it.
    pub(super) fn has_room(&self) -> bool {
        let held = self.held.lock();
        held.stored.len() + held.names.len() + 3 <= STORED
    }

    fn change(&self, change: impl FnOnce(&mut Held)) {
        let mut held = self.held.lock();
        change(&mut held);
        let stored = held
            .stored
            .iter()
            .chain(&held.codes)
            .map(|t| (&**t, Of::Secret));
        let names = held.names.iter().map(|t| (&**t, Of::Name));
        let typed = held.typed.iter().map(|t| (&*t.text, Of::Typed));
        held.masks = Masks::of(stored.chain(names).chain(typed)).map(Arc::new);
        self.holds.store(held.masks.is_some(), Ordering::Release);
    }

    fn masks(&self) -> Option<Arc<Masks>> {
        if !self.holds.load(Ordering::Acquire) {
            return None;
        }
        self.held.lock().masks.clone()
    }

    /// Takes out of a text what must never be shown. Do it before the text is cut.
    pub(crate) fn scrub(&self, text: &str) -> String {
        let scrubbed = self.masks().and_then(|masks| masks.scrub(text));
        scrubbed.unwrap_or_else(|| text.to_string())
    }

    /// How many bytes beside a part of a file [`scrub_part`](Book::scrub_part) has to see: 0 when nothing is
    /// held.
    pub(crate) fn reach(&self) -> usize {
        self.masks().map_or(0, |masks| masks.reach())
    }

    /// The bytes of `part` without what must never be shown, also where a secret begins before the part or
    /// ends behind it.
    pub(crate) fn scrub_part(&self, bytes: &[u8], part: Range<usize>) -> Vec<u8> {
        match self.masks() {
            Some(masks) => masks.scrub_part(bytes, part),
            None => bytes[part].to_vec(),
        }
    }

    /// [`scrub`](Book::scrub) for a text that Chrome or a script has cut already, which `…` or `...` says: a
    /// part of a secret beside a cut goes too.
    pub(crate) fn scrub_cut(&self, text: &str) -> String {
        let Some(masks) = self.masks() else {
            return text.to_string();
        };
        let text = masks.scrub(text).map_or(Cow::Borrowed(text), Cow::Owned);
        if text.contains('…') || text.contains("...") {
            masks.scrub_parts(&text)
        } else {
            text.into_owned()
        }
    }

    /// The first `max` characters of a text of any length, on one line and without what must not be shown.
    pub(crate) fn line(&self, text: &str, max: usize) -> String {
        clean(&self.scrub_start(text, max), max)
    }

    /// [`scrub_cut`](Book::scrub_cut) for a text of which only the first `max` characters are wanted. It has
    /// a few more.
    pub(crate) fn scrub_start(&self, text: &str, max: usize) -> String {
        match self.masks() {
            Some(masks) => self.scrub_cut(&masks.start(text, max)),
            None => text.to_string(),
        }
    }

    /// A text to compare with what the agent gives, which would tell it a stored secret letter by letter. A
    /// password that it typed itself stays: a short one is a part of other words.
    pub(crate) fn scrub_stored(&self, text: &str) -> String {
        let scrubbed = self.masks().and_then(|masks| masks.scrub_stored(text));
        scrubbed.unwrap_or_else(|| text.to_string())
    }

    /// Whether it is worth a closer look if a text has a stored secret in it.
    pub(super) fn may_have_stored(&self, text: &str) -> bool {
        self.masks()
            .is_some_and(|masks| masks.may_have_stored(text))
    }

    /// Whether a text has anything stored in it, of which no action may leave a part.
    pub(crate) fn has_stored_or_name(&self, text: &str) -> bool {
        self.masks()
            .is_some_and(|masks| masks.has_stored_or_name(text))
    }

    /// Whether a text has a stored password or code in it.
    pub(crate) fn has_stored(&self, text: &str) -> bool {
        self.masks().is_some_and(|masks| masks.has_stored(text))
    }

    /// Takes over what an earlier browser of the session left. `keep` writes every change of it down.
    pub(crate) fn remember(&self, marks: Marks, keep: Keep) {
        *self.noted.lock() = Noted {
            marks,
            keep: Some(keep),
        };
    }

    /// Notes that a stored secret is about to be typed, from when on no script runs, which could read it.
    /// True when it was filled before.
    pub(super) fn filling(&self, name: &str) -> Result<bool> {
        let mut noted = self.noted.lock();
        if noted.marks.scripted {
            fail!(Refused, "{SCRIPTED}");
        }
        self.fills.fetch_add(1, Ordering::AcqRel);
        if noted.marks.filled.iter().any(|n| n == name) {
            return Ok(true);
        }
        noted.change(|marks| marks.filled.push(name.to_string()))?;
        Ok(false)
    }

    /// Takes that back: nothing was typed.
    pub(super) fn not_filled(&self, name: &str) {
        let gone = |marks: &mut Marks| marks.filled.retain(|n| n != name);
        if let Err(e) = self.noted.lock().change(gone) {
            tracing::warn!("a secret that was not filled counts as filled: {e}");
        }
    }

    /// Whether a stored secret was filled, in this browser or one before it.
    pub(crate) fn filled(&self) -> bool {
        !self.noted.lock().marks.filled.is_empty()
    }

    /// How often a fill began, for what must not run beside one.
    pub(super) fn fills(&self) -> u64 {
        self.fills.load(Ordering::Acquire)
    }

    /// Notes that a script of the agent is about to run: it may wait in any tab for what is filled later.
    pub(crate) fn scripting(&self) -> Result<()> {
        let mut noted = self.noted.lock();
        if !noted.marks.filled.is_empty() {
            fail!(Refused, "{FILLED}");
        }
        if !noted.marks.scripted {
            noted.change(|marks| marks.scripted = true)?;
        }
        Ok(())
    }

    pub(super) fn scripted(&self) -> bool {
        self.noted.lock().marks.scripted
    }

    pub(crate) fn set_folders(&self, folders: Folders) {
        *self.folders.lock() = Arc::new(folders);
    }

    pub(crate) fn folders(&self) -> Arc<Folders> {
        self.folders.lock().clone()
    }
}

fn add(list: &mut Vec<String>, text: &str, most: usize) {
    if text.is_empty() {
        return;
    }
    list.retain(|t| t != text);
    list.push(text.to_string());
    let over = list.len().saturating_sub(most);
    list.drain(..over);
}

impl Noted {
    /// Changes the marks, once they are written down.
    fn change(&mut self, change: impl FnOnce(&mut Marks)) -> Result<()> {
        let mut next = self.marks.clone();
        change(&mut next);
        if let Some(keep) = &self.keep {
            keep(&next)?;
        }
        self.marks = next;
        Ok(())
    }
}
