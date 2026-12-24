//! Where an action is about to land, for whoever watches.

use std::collections::BTreeMap;
use std::sync::Arc;

use super::{Tabs, Weak};
use crate::Page;
use crate::act::Spot;

/// An action that is about to land, in CSS pixels of its tab's view.
#[derive(Clone, Debug, PartialEq)]
pub struct Aim {
    pub tab: String,
    /// `browser_click`.
    pub tool: &'static str,
    pub x: f64,
    pub y: f64,
    /// The element's box: left, top, width, height.
    pub r#box: [f64; 4],
}

type Watcher = Arc<dyn Fn(Aim) + Send + Sync>;

#[derive(Default)]
pub(super) struct Watchers {
    next: u64,
    list: BTreeMap<u64, Watcher>,
}

/// Dropped, its function is called no more.
#[must_use = "the function goes with it"]
pub struct Watching {
    tabs: Weak,
    id: u64,
}

impl Drop for Watching {
    fn drop(&mut self) {
        if let Some(tabs) = self.tabs.upgrade() {
            tabs.aims.lock().list.remove(&self.id);
        }
    }
}

impl Tabs {
    /// Calls `f` before an action of any tab lands. It must not wait: the action does not wait for it.
    pub fn on_aim(&self, f: impl Fn(Aim) + Send + Sync + 'static) -> Watching {
        let mut aims = self.0.aims.lock();
        aims.next += 1;
        let id = aims.next;
        aims.list.insert(id, Arc::new(f));
        Watching {
            tabs: Arc::downgrade(&self.0),
            id,
        }
    }

    fn aimed(&self, aim: &Aim) {
        let watchers: Vec<Watcher> = self.0.aims.lock().list.values().cloned().collect();
        for watcher in watchers {
            watcher(aim.clone());
        }
    }
}

impl Page {
    /// Whether anybody watches where actions land.
    pub(crate) fn is_watched(&self) -> bool {
        self.tabs()
            .is_some_and(|tabs| !tabs.0.aims.lock().list.is_empty())
    }

    /// Tells where an action lands; one without a name is a step of another.
    pub(crate) fn aim(&self, tool: &'static str, spot: &Spot) {
        if tool.is_empty() || spot.option {
            return;
        }
        if let Some(tabs) = self.tabs() {
            tabs.aimed(&Aim {
                tab: self.tab(),
                tool,
                x: spot.x,
                y: spot.y,
                r#box: spot.area,
            });
        }
    }
}
