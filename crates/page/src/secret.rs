//! What must not be shown: typed passwords and stored secrets. A stored secret is typed here and is in no
//! answer, notice, address or picture.

mod book;
mod edits;
mod forms;
mod masks;
mod seen;

use std::collections::HashSet;
use std::future::Future;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use cdp::Session;
use serde::Deserialize;
use serde_json::json;

use crate::error::fail;
use crate::refs::Element;
use crate::world::{Object, World};
use crate::{Error, Kind, Page, Result, Tabs};

use book::FieldKey;
pub use book::Marks;
pub(crate) use book::{Book, FILLED, MASK};
pub(crate) use seen::Drawn;

const FILL: &str = include_str!("secret/fill.js");
/// What our world in a page calls when a filled field begins or ends to show its text.
const TOLD: &str = "durablebrowsersShown";
/// How long the field may take the text.
const TYPING: Duration = Duration::from_secs(10);
/// When a page that works on what was typed a moment later has done so.
const LATER: Duration = Duration::from_millis(60);

#[derive(Default)]
pub(crate) struct State {
    /// The fills whose secret may be readable on the screen.
    shown: HashSet<u64>,
    /// The fields a stored secret went into, by session and node.
    fields: HashSet<(String, i64)>,
    /// The sessions that tell when a secret shows.
    told: HashSet<String>,
}

/// What a field is, told by our own world of its frame: the page cannot make it lie.
#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SecretField {
    /// `INPUT`.
    pub tag: String,
    /// The input's type, as the browser reads it.
    pub r#type: String,
    pub autocomplete: String,
    /// The origin of the field's own frame: a secret's sites are checked against it.
    pub origin: String,
    #[serde(rename = "document")]
    same_document: bool,
    visible: bool,
    editable: bool,
}

/// What a secret is, which decides the fields that take it.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SecretKind {
    Password,
    /// A text that may be read on the screen, as a user name.
    Text,
    /// A one-time code.
    Code,
}

/// A secret to type.
pub struct Given {
    pub text: String,
    pub kind: SecretKind,
}

/// What became of a secret that was typed.
#[derive(Debug)]
pub enum SecretFill {
    Done {
        /// The field.
        what: String,
        /// What the page made of the text, when the field holds something else now.
        kept: Option<&'static str>,
    },
    /// It may be in the field, or not.
    Unsure(Error),
}

/// What the typing answers.
#[derive(Default, Deserialize)]
struct Typed {
    done: String,
    /// What the field holds, when it is not the text.
    kept: Option<String>,
    /// The field takes only so many characters, and the text had more.
    #[serde(default)]
    cut: bool,
}

impl SecretKind {
    /// Why a field does not take a secret of this kind, `None` when it does.
    pub fn refused_by(self, field: &SecretField) -> Option<&'static str> {
        if field.tag != "INPUT" {
            return Some("a secret goes into an input field, not into this element");
        }
        let one_time = field
            .autocomplete
            .split_whitespace()
            .any(|word| word == "one-time-code");
        let kind = field.r#type.as_str();
        match self {
            SecretKind::Password if kind != "password" => {
                Some("a password goes only into a password field")
            }
            SecretKind::Text if !matches!(kind, "text" | "email") => {
                Some("a text secret goes only into a text or an e-mail field")
            }
            SecretKind::Code
                if !(matches!(kind, "text" | "tel" | "number")
                    || (one_time && kind == "password")) =>
            {
                Some(
                    "a one-time code goes only into a text, tel or number field, or one that asks for a one-time code",
                )
            }
            _ => None,
        }
    }
}

/// The main frame shows another document. One that is gone back to tells anew what it shows.
pub(crate) fn new_document(page: &Page, _url: &str) {
    let mut state = page.parts().secret.lock();
    state.shown.clear();
    state.fields.clear();
}

impl Tabs {
    /// Has the session know what became of its secrets in a browser before this one: `values` are masked
    /// again. `keep` writes down each change of the marks, before what it is about happens; when it fails,
    /// that does not happen.
    pub fn remember<'a>(
        &self,
        marks: Marks,
        values: impl IntoIterator<Item = (&'a str, SecretKind)>,
        keep: impl Fn(&Marks) -> Result<()> + Send + Sync + 'static,
    ) {
        self.0.book.remember(marks, Arc::new(keep));
        for (value, kind) in values {
            self.0.book.hold_kind(value, kind);
        }
    }
}

impl Page {
    /// Whether a stored secret that was filled is known to be readable on the tab's screen. A password field
    /// shows dots, and counts only while the page shows its text; any other counts until another document is
    /// there.
    pub fn secret_shown(&self) -> bool {
        !self.parts().secret.lock().shown.is_empty()
    }

    /// Whether a stored secret was filled in the session, whose cookies and storage may hold it since then.
    pub fn secret_filled(&self) -> bool {
        self.book().filled()
    }

    /// Refuses when no stored secret may be filled in the session any more.
    pub fn may_fill_secret(&self) -> Result<()> {
        if self.book().scripted() {
            fail!(Refused, "{}", book::SCRIPTED);
        }
        Ok(())
    }

    /// Whether a stored secret went into a field: it takes no other typing, because a part of a secret is in
    /// no form that is masked.
    pub(crate) fn holds_secret(&self, element: &Element) -> bool {
        self.has_secret_at(element.frame.session.id(), element.node)
    }

    /// [`holds_secret`](Page::holds_secret) for a node of a session.
    pub(crate) fn has_secret_at(&self, session: &str, node: i64) -> bool {
        let key = (session.to_string(), node);
        self.parts().secret.lock().fields.contains(&key)
    }

    /// A field for the book: node ids begin anew with a document.
    pub(crate) fn field_key(&self, session: &str, node: i64) -> FieldKey {
        (format!("{session} {}", self.ref_epoch()), node)
    }

    /// Something else was typed in place of the secret.
    pub(crate) fn secret_replaced(&self, element: &Element) {
        let key = (element.frame.session.id().to_string(), element.node);
        self.parts().secret.lock().fields.remove(&key);
    }

    /// The fields a stored secret went into, by session and node.
    pub(crate) fn secret_fields(&self) -> HashSet<(String, i64)> {
        self.parts().secret.lock().fields.clone()
    }

    /// Types the stored secret of a name into a field, in place of what it held. `give` is asked last, with
    /// what the field is and the origin of its own frame: it refuses, or hands out the text. The field is
    /// looked at once more in the turn of the page that types it. Whoever gives this up before it ends
    /// leaves the secret for filled.
    pub async fn fill_secret<F, G>(
        &self,
        r: &str,
        name: &str,
        kind: SecretKind,
        give: F,
    ) -> Result<SecretFill>
    where
        F: FnOnce(SecretField) -> G,
        G: Future<Output = Result<Given>>,
    {
        self.may_fill_secret()?;
        let element = self.element(r)?;
        let book = self.book();
        self.no_dialog()?;
        let world = self.world("secret");
        let object = world.element(r, &element).await?;
        let field: SecretField = world.call(&object, PROBE, &[]).await?;
        if !field.same_document {
            fail!(
                Refused,
                "the secret was not filled: the field is not of its frame's document"
            );
        }
        if !field.visible {
            fail!(Hidden, "{r} ({}) is not visible", element.what);
        }
        if !field.editable {
            fail!(Disabled, "{r} ({}) takes no text", element.what);
        }
        let takes = |kind: SecretKind| match kind.refused_by(&field) {
            Some(why) => fail!(Refused, "the secret was not filled: {why}"),
            None => Ok(()),
        };
        takes(kind)?;
        if !book.has_room() {
            fail!(
                Refused,
                "the secret was not filled: this browser has seen too many of them: open another one with browser_open {{\"new\": true}}"
            );
        }
        let given = give(field.clone()).await?;
        // The owner may have changed it meanwhile.
        takes(given.kind)?;
        if given.text.is_empty() {
            fail!(Refused, "the secret was not filled: it is empty");
        }
        let session = &element.frame.session;
        self.hear_shown(session).await?;

        // From here on the text may be in the page, whatever the answer is and whether anybody waits for it.
        let hold = |text: &str| book.hold_kind(text, given.kind);
        hold(&given.text);
        let filled_before = book.filling(name)?;
        static FILLS: AtomicU64 = AtomicU64::new(0);
        let id = FILLS.fetch_add(1, Ordering::Relaxed);
        let key = (session.id().to_string(), element.node);
        let field_before = {
            let mut state = self.parts().secret.lock();
            if field.r#type != "password" {
                state.shown.insert(id);
            }
            !state.fields.insert(key.clone())
        };
        let args = [
            given.text.as_str().into(),
            field.origin.as_str().into(),
            field.r#type.as_str().into(),
            TOLD.into(),
            id.into(),
        ];
        let typing = tokio::time::timeout(TYPING, world.call::<Typed>(&object, FILL, &args));
        let done = self.unless_dialog(typing).await;
        let typed = match done {
            Ok(Ok(Ok(typed))) => typed,
            Err(dialog) => return Ok(unsure(r, dialog.kind, &dialog.text)),
            // Not the browser's own words: they may quote a part of the text.
            _ => Typed::default(),
        };
        let nothing = match typed.done.as_str() {
            "ok" => {
                let mut kept = typed.kept;
                if let Some(text) = &kept {
                    hold(text);
                }
                if let Some(later) = self.kept_later(&world, &object).await
                    && kept.as_ref().unwrap_or(&given.text) != &later
                {
                    hold(&later);
                    kept = Some(later);
                }
                return Ok(SecretFill::Done {
                    what: element.what,
                    kept: kept.map(|kept| match kept.as_str() {
                        "" => "the field is empty again: the page took the text, or did not keep it",
                        _ if typed.cut => {
                            "the field takes fewer characters than the secret has, so a part of it is missing"
                        }
                        _ => "the page changed what was typed",
                    }),
                });
            }
            "origin" => "the field's frame went to another site before it was typed",
            "type" => "the field changed its type before it was typed",
            "focus" => "the field did not take the focus",
            _ => return Ok(unsure(r, Kind::Browser, "the page gave no sure answer")),
        };
        if !filled_before {
            book.not_filled(name);
        }
        let mut state = self.parts().secret.lock();
        state.shown.remove(&id);
        if !field_before {
            state.fields.remove(&key);
        }
        fail!(Refused, "the secret was not filled: {nothing}");
    }

    /// What the field holds a moment later, `None` when it is not there any more.
    async fn kept_later(&self, world: &World, field: &Object) -> Option<String> {
        tokio::time::sleep(LATER).await;
        let read = world.call::<String>(field, "function () { return this.value }", &[]);
        let read = tokio::time::timeout(Duration::from_secs(1), self.unless_dialog(read)).await;
        read.ok()?.ok()?.ok()
    }

    /// Has our world in a session's pages tell when a filled field shows its text.
    async fn hear_shown(&self, session: &Session) -> Result<()> {
        let id = session.id().to_string();
        if self.parts().secret.lock().told.contains(&id) {
            return Ok(());
        }
        let weak = self.weak();
        let hearing = session.on("Runtime.bindingCalled", move |e| {
            #[derive(Deserialize)]
            struct Called {
                name: String,
                payload: String,
            }
            let (Some(page), Some(called)) = (weak.get(), e.read::<Called>()) else {
                return;
            };
            let Some((id, now)) = called.payload.split_once(' ') else {
                return;
            };
            if let (TOLD, Ok(id)) = (called.name.as_str(), id.parse()) {
                let mut state = page.parts().secret.lock();
                if now == "shown" {
                    state.shown.insert(id);
                } else {
                    state.shown.remove(&id);
                }
            }
        });
        session
            .tell(
                "Runtime.addBinding",
                json!({"name": TOLD, "executionContextName": crate::world::NAME}),
            )
            .await?;
        hearing.keep();
        self.parts().secret.lock().told.insert(id);
        Ok(())
    }

    #[cfg(any(test, feature = "probe"))]
    pub(crate) fn secret_shows(&self) {
        self.parts().secret.lock().shown.insert(u64::MAX);
    }
}

fn unsure(r: &str, kind: Kind, why: &str) -> SecretFill {
    SecretFill::Unsure(Error::new(
        kind,
        format!("{why} (the secret may have been typed into {r}: look with browser_snapshot)"),
    ))
}

const PROBE: &str = "function () {
  this.scrollIntoViewIfNeeded?.()
  return {
    tag: this.tagName,
    type: String(this.type || '').toLowerCase(),
    autocomplete: String(this.getAttribute('autocomplete') || '').toLowerCase(),
    origin: String(self.origin),
    document: this.ownerDocument === document,
    visible: this.checkVisibility({visibilityProperty: true}) && this.getClientRects().length > 0,
    editable: !this.matches(':disabled') && !this.readOnly,
  }
}";

#[cfg(test)]
mod leaks;
#[cfg(test)]
mod real;
#[cfg(test)]
mod tests;
