//! Why an element was not ready: what is in the way, the call that helps, and the page around it.

use super::{Act, Kind, LIMIT, Seen, script};
use crate::refs::Element;
use crate::world::{Arg, Object};
use crate::{Error, clean};

const BLOCKER: &str = script!("blocker.js");
const CLOSER: &str = script!("closer.js");
const WHY_HIDDEN: &str = script!("why_hidden.js");
const OPENER: &str = script!("opener.js");
const MISSING: &str = script!("missing.js");

/// The most lines of the page an error ends with.
const LINES: usize = 6;

impl Act {
    pub(super) async fn explain(&self, name: &str, element: &Element, seen: &Seen) -> Error {
        let what = format!("{name} ({})", element.what);
        let own = self.world.element(name, element).await.ok();
        // What turns on and off takes no Enter.
        let key = match element.what.split(' ').next() {
            Some("checkbox" | "radio" | "switch") => "Space",
            _ => "Enter",
        };
        let (kind, mut text) = match seen.state.as_str() {
            "hidden" => (Kind::Hidden, self.hidden(&what, element, own).await),
            "outside" => (
                Kind::Hidden,
                format!(
                    "{what} could not be scrolled into view: what holds it is closed or cuts it off. Open that first, or press {key} on it: browser_press {{\"ref\":\"{name}\",\"key\":\"{key}\"}}"
                ),
            ),
            "covered" => (Kind::Covered, self.covered(&what, seen).await),
            "disabled" => (Kind::Disabled, self.disabled(&what, element, own).await),
            "untouchable" => (
                Kind::Disabled,
                format!(
                    "{what} lets the pointer through (pointer-events: none), as a control does that is off for now: do first what the page asks for"
                ),
            ),
            "readonly" => (
                Kind::Disabled,
                format!(
                    "{what} is read-only: the page sets it itself. Click it to open what does: browser_click {{\"ref\":\"{name}\"}}"
                ),
            ),
            "moving" => (
                Kind::Moving,
                format!(
                    "{what} has not stopped moving for {} s: act on it without the pointer, browser_press {{\"ref\":\"{name}\",\"key\":\"{key}\"}}",
                    LIMIT.as_secs()
                ),
            ),
            _ => {
                return Error::new(
                    Kind::TimedOut,
                    format!(
                        "{what}: the page did not answer in {} s: its script is busy. Wait with browser_wait, or load it again with browser_navigate",
                        LIMIT.as_secs()
                    ),
                );
            }
        };
        if let Some(around) = self.page.around(element, LINES).await {
            for line in around.lines().take(LINES) {
                text.push('\n');
                text.push_str(line);
            }
        }
        Error::new(kind, text)
    }

    async fn hidden(&self, what: &str, element: &Element, own: Option<Object>) -> String {
        let help = "take a new snapshot to see what the page shows now";
        let Some(own) = own else {
            return format!("{what} is not visible: {help}");
        };
        let why: String = self
            .world
            .call(&own, WHY_HIDDEN, &[])
            .await
            .unwrap_or_default();
        let why = match clean(&self.page.book().scrub_cut(&why), 100) {
            why if why.is_empty() => String::new(),
            why => format!(" ({why})"),
        };
        if let Ok(Some(opener)) = self.world.call_object(&own, OPENER, &[]).await
            && let Some(by) = self.describe(&element.frame, &opener).await
        {
            return format!(
                "{what} is not visible{why}: {by} shows it, browser_click {{\"ref\":\"{}\"}}",
                by.name
            );
        }
        format!("{what} is not visible{why}: {help}")
    }

    async fn covered(&self, what: &str, seen: &Seen) -> String {
        let by_nothing =
            format!("{what} is covered by another element: take a new snapshot to see what it is");
        let Some((on, frame)) = &seen.on else {
            return by_nothing;
        };
        let args = [Arg::from(seen.at[0]), Arg::from(seen.at[1])];
        let Ok(Some(over)) = self.world.call_object(on, BLOCKER, &args).await else {
            return by_nothing;
        };
        let named = self.describe(frame, &over).await;
        let by = match &named {
            Some(named) => named.to_string(),
            None => match self.tag(&over).await {
                Some(tag) => tag,
                None => return by_nothing,
            },
        };
        if let Ok(Some(closer)) = self.world.call_object(&over, CLOSER, &[]).await
            && let Some(button) = self.describe(frame, &closer).await
        {
            return format!(
                "{what} is covered by {by}: close it first with {button}, browser_click {{\"ref\":\"{}\"}}",
                button.name
            );
        }
        let role = named.as_ref().map(|n| n.what.split(' ').next());
        match role.flatten() {
            Some("dialog" | "alertdialog" | "menu" | "listbox" | "tooltip") => format!(
                "{what} is covered by {by}: close it first, browser_press {{\"key\":\"Escape\"}}"
            ),
            Some(_) => format!(
                "{what} is covered by {by}: finish or close that first, or scroll so that it is free"
            ),
            None => format!(
                "{what} is covered by {by}, which has no name: it may be a page that still loads, browser_wait {{\"quiet\":500}}"
            ),
        }
    }

    async fn disabled(&self, what: &str, element: &Element, own: Option<Object>) -> String {
        if let Some(own) = own
            && let Ok(Some(field)) = self.world.call_object(&own, MISSING, &[]).await
            && let Some(field) = self.describe(&element.frame, &field).await
        {
            return format!(
                "{what} is disabled: its form still wants {field}, browser_fill {{\"fields\":[{{\"ref\":\"{}\",\"value\":\"…\"}}]}}",
                field.name
            );
        }
        format!(
            "{what} is disabled and stayed so for {} s: do first what the page asks for before it",
            LIMIT.as_secs()
        )
    }
}
