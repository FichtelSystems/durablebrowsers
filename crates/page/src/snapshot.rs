//! The page as short text, with refs on what can be operated.

mod around;
pub(crate) mod outline;
pub(crate) mod rows;

use std::sync::Arc;

use crate::error::fail;
use crate::tree::{self, Forest, Source};
use crate::{Page, Result, clean, diff};

use outline::{Masks, Outline};

/// How long an answer is when its caller sets no size.
pub(crate) const MAX_CHARS: usize = 20_000;

/// What a snapshot shows.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Mode {
    /// Everything the page says: text, structure and what can be operated.
    #[default]
    Full,
    /// What can be operated, with the headings and the landmarks around it, and no text.
    Interactive,
}

#[derive(Clone, Debug)]
pub struct SnapshotOptions {
    pub mode: Mode,
    /// A ref: only this element and what it holds.
    pub part: Option<String>,
    /// Where the text is cut, at a line; 0 for the default.
    pub max_chars: usize,
    /// The first line.
    pub offset: usize,
}

impl Default for SnapshotOptions {
    fn default() -> SnapshotOptions {
        SnapshotOptions {
            mode: Mode::Full,
            part: None,
            max_chars: MAX_CHARS,
            offset: 0,
        }
    }
}

/// A page, or what changed on it, as lines.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Text {
    /// Ready for an answer: when lines are left, its last line says how many, of what kind, and the call
    /// that goes on.
    pub text: String,
    /// How many lines are left.
    pub more: usize,
    /// The offset that goes on.
    pub next: usize,
}

#[derive(Default)]
pub(crate) struct State {
    /// What the agent saw last, with the epoch of its refs.
    last: Option<(u64, Arc<Outline>)>,
    masks: Masks,
}

/// The refs were dropped: the next snapshot is read whole.
pub(crate) fn forget(page: &Page) {
    *page.parts().snapshot.lock() = State::default();
}

impl Page {
    /// The page as text. What it shows is what [`changes`](Page::changes) compares with, also when the
    /// text is a part of it.
    pub async fn snapshot(&self, o: &SnapshotOptions) -> Result<Text> {
        let part = match &o.part {
            Some(name) => Some((name, self.element(name)?)),
            None => None,
        };
        let (outline, _) = self.look().await?;
        let part = match part {
            None => None,
            Some((name, element)) => match outline.find(element.number) {
                Some(at) => Some(at),
                None => fail!(
                    StaleRef,
                    "{name} ({}) is not on the page any more: a snapshot without ref shows what is",
                    element.what
                ),
            },
        };
        Ok(outline.cut(&outline.rows(o.mode, part), o))
    }

    /// What changed since the last snapshot of this document, with what happened beside it; the whole page
    /// when it is another document.
    pub async fn changes(&self) -> Result<Text> {
        let (now, before) = self.look().await?;
        let mut head = String::new();
        for notice in self.take_notices() {
            head.push_str(&notice);
            head.push('\n');
        }
        let mut answer = match before {
            Some(before) => diff::changes(&before, &now),
            None => Some(diff::whole(&now)),
        };
        if answer.is_none() && head.is_empty() {
            head.push_str("nothing changed on the page\n");
        }
        let mut text = answer.take().unwrap_or_else(|| Text {
            text: String::new(),
            more: 0,
            next: 0,
        });
        text.text.insert_str(0, &head);
        Ok(text)
    }

    /// Reads the page as what the agent sees now, and says what it saw of the same document before.
    async fn look(&self) -> Result<(Arc<Outline>, Option<Arc<Outline>>)> {
        let (epoch, outline) = self.outline().await?;
        let now = Arc::new(outline);
        let mut state = self.parts().snapshot.lock();
        let before = state.last.replace((epoch, now.clone()));
        let before = before
            .filter(|(of, outline)| *of == epoch && outline.document == now.document)
            .map(|(_, outline)| outline);
        Ok((now, before))
    }

    /// The page as it is now, with refs, and the epoch they are of. It does not count as seen by the agent.
    pub(crate) async fn outline(&self) -> Result<(u64, Outline)> {
        let mut tries = 0;
        loop {
            let before = self.ref_epoch();
            let sources = tree::fetch(self).await?;
            tries += 1;
            // A page that was left while it was read: its elements get no refs.
            if self.ref_epoch() != before && tries < 3 {
                continue;
            }
            return self.outline_of(&sources);
        }
    }

    fn outline_of(&self, sources: &[Source]) -> Result<(u64, Outline)> {
        let book = self.book();
        let forest = Forest::grow(sources, &|text| book.scrub(text))?;
        let mut masks = self.parts().snapshot.lock().masks.clone();
        // A page may have made a text of it that nobody knows.
        masks.extend(self.secret_fields());
        let tab = self.ref_tab();
        let mut table = self.0.refs.lock();
        let epoch = table.epoch();
        table.read_anew();
        let outline = Outline::of(&forest, tab, Some(&mut *table), &mut masks);
        drop(table);
        let mut state = self.parts().snapshot.lock();
        if self.ref_epoch() == epoch {
            state.masks.extend(masks);
        }
        Ok((epoch, outline))
    }

    /// Whether a text is on the page as a snapshot shows it, frames included: what `browser_wait` looks for.
    /// Spaces and case do not count.
    pub(crate) async fn shows(&self, text: &str) -> Result<bool> {
        let sources = tree::fetch(self).await?;
        let book = self.book();
        let forest = Forest::grow(&sources, &|text| book.scrub_stored(text))?;
        let mut masks = self.secret_fields();
        let outline = Outline::of(&forest, String::new(), None, &mut masks);
        let said = book.scrub_stored(&outline.said_in_all());
        Ok(said
            .to_lowercase()
            .contains(&clean(text, 300).to_lowercase()))
    }
}

impl Outline {
    /// The names and values of the page, one after the other.
    fn said_in_all(&self) -> String {
        let mut all = String::new();
        for part in self.items.iter().flat_map(|i| [&i.name, &i.value]) {
            if !part.is_empty() {
                all.push_str(part);
                all.push(' ');
            }
        }
        all
    }
}

#[cfg(test)]
mod tests;
