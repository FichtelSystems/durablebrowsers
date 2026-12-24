//! Which tabs a session has, and which one calls act on.

use tokio::sync::watch;

use crate::Page;

pub(crate) struct State {
    pub(crate) list: Vec<Entry>,
    /// The tab calls act on: one of the list, or the last one of a session that is lost.
    pub(super) shown: watch::Sender<Page>,
    /// The targets that were selected before, the latest last.
    pub(super) recent: Vec<String>,
    pub(crate) next: u32,
    /// Every target that was the session's, for what comes late from one that closed.
    pub(super) known: Vec<String>,
    pub(super) closed: bool,
    /// How the last tab went while another was still being attached: the session is lost only when that one
    /// does not come.
    pub(super) losing: Option<Lost>,
}

pub(crate) struct Entry {
    pub(crate) id: String,
    pub(crate) target: String,
    /// Where it was sent when it opened.
    pub(super) url: String,
    /// `None` until it is attached.
    pub(crate) page: Option<Page>,
    pub(super) ready: watch::Sender<bool>,
}

/// A tab as a list shows it.
#[derive(Clone, Debug, PartialEq)]
pub struct Tab {
    pub id: String,
    pub url: String,
    pub title: String,
    pub selected: bool,
}

/// How a session lost its last tab.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Lost {
    Crashed,
    Closed,
    /// Let go of, by us or by the browser, while the tab may still be there.
    Detached,
    /// The browser went.
    Browser,
}

impl Lost {
    pub fn as_str(self) -> &'static str {
        match self {
            Lost::Crashed => "crashed",
            Lost::Closed => "closed",
            Lost::Detached => "detached",
            Lost::Browser => "browser gone",
        }
    }
}

impl State {
    pub(crate) fn at(&self, target: &str) -> Option<usize> {
        self.list.iter().position(|e| e.target == target)
    }

    pub(crate) fn selected(&self) -> Page {
        self.shown.borrow().clone()
    }

    pub(super) fn new_id(&mut self) -> String {
        let id = format!("t{}", self.next);
        self.next += 1;
        id
    }

    pub(super) fn attached_besides(&self, target: &str) -> usize {
        let others = self.list.iter().filter(|e| e.target != target);
        others.filter(|e| e.page.is_some()).count()
    }

    /// How the session was lost, once no tab is left that may still come.
    pub(super) fn lost_now(&mut self) -> Option<Lost> {
        self.losing.take_if(|_| self.list.is_empty())
    }

    /// Takes a tab out of the list. When it was the selected one the answer is the one selected now: the one
    /// before it, never one that is still being attached.
    pub(super) fn remove(&mut self, at: usize) -> (Entry, Option<Page>) {
        let gone = self.list.remove(at);
        self.recent.retain(|t| *t != gone.target);
        if self.selected().target() != gone.target {
            return (gone, None);
        }
        let attached = |t: &String| {
            self.list
                .iter()
                .find(|e| e.target == *t && e.page.is_some())
        };
        let next = match self.recent.iter().rev().find_map(attached) {
            Some(entry) => Some(entry),
            None => self.list.iter().find(|e| e.page.is_some()),
        };
        let next = next.and_then(|e| e.page.clone());
        if let Some(next) = &next {
            self.recent.retain(|t| t != next.target());
            self.shown.send_replace(next.clone());
        }
        (gone, next)
    }

    pub(super) fn know(&mut self, target: &str) {
        if self.known.len() >= 100 {
            self.known.remove(0);
        }
        self.known.push(target.to_string());
    }
}
