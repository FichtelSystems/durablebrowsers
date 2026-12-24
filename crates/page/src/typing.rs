//! Typing into a field, and what the page made of it.

use serde::Deserialize;
use serde_json::{Value, json};

use crate::act::{Act, Acted, Need, Spot, script};
use crate::error::fail;
use crate::forms::written_as;
use crate::keys::Chord;
use crate::pointer::{Before, ClickOptions};
use crate::refs::Element;
use crate::world::{Arg, Object};
use crate::{Kind, Page, Result, clean};

const FIELD: &str = script!("field.js");
const FOCUSED: &str = script!("focused_field.js");
const READ: &str = script!("read_field.js");
const CARET: &str = script!("place_caret.js");

/// What is said of a field that went as it took its value, on a page that stayed.
pub(crate) const UNREAD: &str = "the page put something else in place of the field at once, so what it holds now was not read: take a new snapshot";

/// What typing did.
#[derive(Clone, Debug, PartialEq)]
pub struct Typed {
    pub acted: Acted,
    /// It was a password: it is masked from now on wherever the page shows it.
    pub masked: bool,
    /// What the page made of the text, when the field holds something else now.
    pub kept: Option<String>,
}

#[derive(Default)]
pub(crate) struct Taken {
    pub(crate) masked: bool,
    pub(crate) kept: Option<String>,
    /// A dialog opened, or the tab closed.
    pub(crate) stopped: bool,
    /// The field was gone once it had the text.
    pub(crate) unread: bool,
}

/// What a field holds.
#[derive(Deserialize)]
pub(crate) struct Holds {
    pub(crate) value: String,
    /// Text with a format, whose spaces are the page's.
    rich: bool,
    /// The type of an input.
    #[serde(default)]
    r#type: String,
    pub(crate) password: bool,
    most: usize,
    number: bool,
    focused: bool,
}

impl Page {
    /// Types a text into a field: in place of what it holds with `clear`, and with Enter behind it with
    /// `submit`.
    pub async fn type_text(&self, r: &str, text: &str, clear: bool, submit: bool) -> Result<Typed> {
        let mut act = Act::begin(self, "browser_type").await?;
        let field = match act.field(r, true).await? {
            Some(field) => field,
            None => act.field_behind(r).await?,
        };
        let spot = act.ready(&field, Need::FIELD, None).await?;
        let before = Before::of(self);
        let mut taken = act.type_into(&field, &spot, text, clear).await?;
        let mut acted = spot.acted();
        if !taken.stopped {
            // A field that sends itself has done so: Enter would go to the page that comes.
            let sent = taken.unread || before.begun(self);
            let mut whole = true;
            if submit && !sent {
                act.renew();
                whole = act.chord(&Chord::enter()).await?;
            }
            acted.navigated = whole && before.settled(self, "").await;
            if submit && sent {
                taken.kept = Some("the page took it before Enter, which was not pressed".into());
            } else if taken.unread && !acted.navigated {
                taken.kept = Some(UNREAD.into());
            }
        }
        Ok(Typed {
            acted,
            masked: taken.masked,
            kept: taken.kept,
        })
    }
}

impl Act {
    /// The ref of the field that a ref means: itself, the one it names or the one it holds.
    pub(crate) async fn field(&self, r: &str, typed: bool) -> Result<Option<String>> {
        let element = self.page.element(r)?;
        let find = async {
            let on = self.world.element(r, &element).await?;
            let field = self.world.call_object(&on, FIELD, &[typed.into()]).await?;
            Result::Ok(match field {
                Some(field) => Some(self.ref_of(r, &element, &field).await),
                None => None,
            })
        };
        match tokio::time::timeout_at(self.end, self.page.unless_dialog(find)).await {
            Ok(found) => match found? {
                // It may have been replaced by its equal, which the wait for it finds.
                Err(e) if matches!(e.kind, Kind::StaleRef | Kind::Browser) => {
                    Ok(Some(r.to_string()))
                }
                found => found,
            },
            Err(_) => Ok(Some(r.to_string())),
        }
    }

    /// The ref of an object that was found from an element, in its frame.
    pub(crate) async fn ref_of(&self, r: &str, element: &Element, object: &Object) -> String {
        let node = self.backend(object).await.unwrap_or(element.node);
        if node == element.node {
            return r.to_string();
        }
        match self.describe(&element.frame, object).await {
            Some(named) => named.name,
            None => {
                let number = self.page.number(&element.frame, node, &element.what);
                self.page.spell(number)
            }
        }
    }

    /// Clicks what is no field itself and takes the one that has the focus then, as editors do that
    /// draw their own text.
    async fn field_behind(&mut self, r: &str) -> Result<String> {
        let spot = self.ready(r, Need::CLICK, None).await?;
        self.placed(r, &spot)?;
        self.click_at(spot.x, spot.y, &ClickOptions::default())
            .await?;
        let found = async { self.world.call_object(&spot.object, FOCUSED, &[]).await };
        let found = tokio::time::timeout_at(self.landing(), self.page.unless_dialog(found)).await;
        match found {
            Ok(Ok(Ok(Some(field)))) => Ok(self.ref_of(r, &spot.element, &field).await),
            Ok(Err(e)) => Err(e),
            _ => fail!(
                Argument,
                "{r} ({}) cannot take text, and no field took the focus when it was clicked: give the ref of a textbox from browser_snapshot",
                spot.element.what
            ),
        }
    }

    /// Reads what a field holds; `settled` waits until the page had its say.
    pub(crate) async fn holds(&self, field: &Object, settled: bool) -> Result<Holds> {
        self.world.call(field, READ, &[Arg::from(settled)]).await
    }

    /// Types into a field that is ready and reads it back.
    pub(crate) async fn type_into(
        &mut self,
        r: &str,
        spot: &Spot,
        text: &str,
        clear: bool,
    ) -> Result<Taken> {
        let (page, end) = (self.page.clone(), self.landing());
        let what = spot.element.what.clone();
        let on = &spot.object;
        let mut taken = Taken::default();
        let mut typed = false;
        let work = async {
            let before = self.holds(on, false).await?;
            // Also in a field that the page put it into itself.
            let secret = || {
                page.holds_secret(&spot.element) || page.book().has_stored_or_name(&before.value)
            };
            if !clear && secret() {
                fail!(
                    Refused,
                    "{r} ({what}) holds a stored secret, to which nothing is added: give clear: true to replace it, and browser_fill_secret fills it again"
                );
            }
            if let Some(form) = written_as(&before.r#type) {
                fail!(
                    Argument,
                    "{r} ({what}) is a {} field, which takes no typing: browser_fill {{\"fields\":[{{\"ref\":\"{r}\",\"value\":\"…\"}}]}} sets it, with {form}",
                    before.r#type
                );
            }
            // Held before the page has it: what it shows of a password is masked from the start.
            if before.password && !text.is_empty() {
                page.book().hold(text);
                taken.masked = true;
            }
            let focus = json!({"objectId": on.id});
            match on.session.0.tell("DOM.focus", focus).await {
                Err(e) if e.says("not focusable") => fail!(
                    Argument,
                    "{r} ({what}) cannot take the focus, so it takes no text: click it first, browser_click {{\"ref\":\"{r}\"}}"
                ),
                done => done?,
            }
            if clear || !before.focused {
                self.world.call::<Value>(on, CARET, &[clear.into()]).await?;
            }
            if text.is_empty() {
                if clear && !before.value.is_empty() && !self.chord(&Chord::backspace()).await? {
                    taken.stopped = true;
                    return Ok(());
                }
                typed = true;
            } else {
                self.input("Input.insertText", json!({"text": text}))
                    .await?;
                typed = true;
            }
            let after = self.holds(on, true).await?;
            // A page that made it a password field meanwhile.
            if after.password && !taken.masked && !text.is_empty() {
                page.book().hold(text);
                taken.masked = true;
            }
            if after.number && after.value.is_empty() && !text.is_empty() {
                fail!(
                    Argument,
                    "{r} ({what}) takes a number: give digits with a point, like 12.5"
                );
            }
            taken.kept = kept(&page, text, clear, &after);
            if clear && taken.kept.is_none() {
                page.secret_replaced(&spot.element);
            }
            Ok(())
        };
        match Act::landed(&page, end, work).await {
            Ok(whole) => taken.stopped |= !whole,
            // It has the text, and that made the page load another one or draw this part anew.
            Err(e) if e.kind == Kind::Browser && typed => taken.unread = true,
            Err(e) => return Err(e),
        }
        Ok(taken)
    }
}

/// What a field holds instead of the text, in words.
fn kept(page: &Page, text: &str, clear: bool, now: &Holds) -> Option<String> {
    let plain = |s: &str| {
        if now.rich {
            s.split_whitespace().collect::<Vec<_>>().join(" ")
        } else {
            s.replace("\r\n", "\n")
        }
    };
    let (want, has) = (plain(text), plain(&now.value));
    if has == want || (!clear && has.contains(&want)) {
        return None;
    }
    if has.is_empty() {
        return Some("the field is empty again: the page did not keep the text".into());
    }
    let count = has.chars().count();
    let typed = want.chars().count();
    if now.most > 0 && count == now.most && typed > count {
        return Some(format!(
            "the field takes at most {} characters: {typed} were given",
            now.most
        ));
    }
    if now.password {
        return Some(format!(
            "the field now holds {count} characters, {typed} were typed"
        ));
    }
    Some(format!(
        "the page made \"{}\" of it",
        clean(&page.scrub(&has), 80)
    ))
}

#[cfg(test)]
mod tests;
