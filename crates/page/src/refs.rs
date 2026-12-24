//! Refs: `e12` names an element of the page an agent has read, `t2e12` one of its second tab. A ref stays
//! the element's for as long as the document lives, and no ref of a document that is gone acts on the next.

use std::collections::HashMap;
use std::sync::Arc;

use crate::error::fail;
use crate::frames::Frame;
use crate::{Page, Result, clean};

/// An element an agent can name.
#[derive(Clone)]
pub(crate) struct Element {
    pub(crate) number: u32,
    /// Its backend node id in its frame's process.
    pub(crate) node: i64,
    /// What it is, for answers and errors: `button "Sign in"`.
    pub(crate) what: String,
    pub(crate) frame: Arc<Frame>,
    /// The first and the last reading of the page that it was in.
    first: u64,
    last: u64,
}

impl Element {
    /// One that no ref names.
    pub(crate) fn unnumbered(frame: Arc<Frame>, node: i64, what: &str) -> Element {
        Element {
            number: 0,
            node,
            what: what.into(),
            frame,
            first: 0,
            last: 0,
        }
    }
}

#[derive(Default)]
pub(crate) struct Table {
    numbers: HashMap<(String, i64), u32>,
    elements: HashMap<u32, Element>,
    last: u32,
    epoch: u64,
    /// Counts how often the page was read as a whole.
    reading: u64,
}

impl Table {
    /// The number a node has already.
    pub(crate) fn known(&self, frame: &Frame, node: i64) -> Option<u32> {
        let key = (frame.session.id().to_string(), node);
        self.numbers.get(&key).copied()
    }

    /// The number an element is named by, the one it has when it was seen before.
    pub(crate) fn number(&mut self, frame: &Arc<Frame>, node: i64, what: String) -> u32 {
        let key = (frame.session.id().to_string(), node);
        let number = *self.numbers.entry(key).or_insert_with(|| {
            self.last += 1;
            self.last
        });
        let first = self.elements.get(&number).map_or(self.reading, |e| e.first);
        self.elements.insert(
            number,
            Element {
                number,
                node,
                what,
                frame: frame.clone(),
                first,
                last: self.reading,
            },
        );
        number
    }

    /// The page is read as a whole now.
    pub(crate) fn read_anew(&mut self) {
        self.reading += 1;
    }

    /// Whether another element was called the same when this one was seen last.
    fn has_twin(&self, of: &Element) -> bool {
        self.elements.values().any(|e| {
            e.number != of.number
                && e.node != of.node
                && e.what == of.what
                && e.frame.session.id() == of.frame.session.id()
                && (e.first..=e.last).contains(&of.last)
        })
    }

    pub(crate) fn epoch(&self) -> u64 {
        self.epoch
    }
}

impl Page {
    /// [`Table::number`] for one element.
    pub(crate) fn number(&self, frame: &Arc<Frame>, node: i64, what: &str) -> u32 {
        self.0.refs.lock().number(frame, node, what.to_string())
    }

    /// Lets an element's ref name the one that took its place in the page.
    pub(crate) fn moved(&self, element: &Element, node: i64) -> Element {
        let mut refs = self.0.refs.lock();
        let moved = Element {
            node,
            ..element.clone()
        };
        let key = (element.frame.session.id().to_string(), node);
        refs.numbers.entry(key).or_insert(element.number);
        refs.elements.insert(element.number, moved.clone());
        moved
    }

    /// Whether another element was called the same when this one was seen last: its name does not tell which
    /// one takes its place.
    pub(crate) fn has_twin(&self, element: &Element) -> bool {
        self.0.refs.lock().has_twin(element)
    }

    /// The ref that a node has besides an element's own.
    pub(crate) fn other_ref(&self, element: &Element, node: i64) -> Option<String> {
        let known = self.0.refs.lock().known(&element.frame, node);
        known
            .filter(|n| *n != element.number)
            .map(|n| self.spell(n))
    }

    /// A number as an agent reads it: with its tab in every tab but the first.
    pub(crate) fn spell(&self, number: u32) -> String {
        format!("{}e{number}", self.ref_tab())
    }

    /// What the refs of this tab begin with.
    pub(crate) fn ref_tab(&self) -> String {
        let tab = self.tab();
        if tab == "t1" { String::new() } else { tab }
    }

    /// The element a ref names.
    pub(crate) fn element(&self, name: &str) -> Result<Element> {
        let digits =
            |s: &str| !s.is_empty() && s.len() < 10 && s.bytes().all(|b| b.is_ascii_digit());
        let parsed = name.rsplit_once('e').filter(|(tab, number)| {
            digits(number) && (tab.is_empty() || tab.strip_prefix('t').is_some_and(digits))
        });
        let Some((tab, number)) = parsed else {
            fail!(
                Argument,
                "{:?} is not a ref: a ref looks like e12 and comes from browser_snapshot or browser_find",
                clean(name, 40)
            );
        };
        if tab != self.ref_tab() {
            let of = if tab.is_empty() { "t1" } else { tab };
            fail!(
                StaleRef,
                "ref {name} is from tab {of}: select it with browser_tabs, or take a new snapshot"
            );
        }
        let number = number.parse().unwrap_or(0);
        match self.0.refs.lock().elements.get(&number) {
            Some(element) => Ok(element.clone()),
            None => fail!(
                StaleRef,
                "ref {name} is not on this page any more: take a new snapshot"
            ),
        }
    }

    /// What a ref stands for, as it was read last: `button "Sign in"`.
    pub fn names(&self, name: &str) -> Option<String> {
        self.element(name).ok().map(|e| e.what)
    }

    /// Drops all refs, as a new document does: the next snapshot is read whole.
    pub(crate) fn forget_refs(&self) {
        let mut refs = self.0.refs.lock();
        *refs = Table {
            epoch: refs.epoch + 1,
            ..Table::default()
        };
        drop(refs);
        crate::snapshot::forget(self);
    }

    /// Drops the refs into one session's frames.
    pub(crate) fn forget_refs_of(&self, session: &str) {
        let mut refs = self.0.refs.lock();
        refs.numbers.retain(|(of, _), _| of != session);
        refs.elements.retain(|_, e| e.frame.session.id() != session);
    }

    /// Counts how often all refs were dropped: a caller with several steps knows by it that refs it was
    /// given earlier are of a page that is gone.
    pub fn ref_epoch(&self) -> u64 {
        self.0.refs.lock().epoch
    }
}
