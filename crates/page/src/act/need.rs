//! What an action asks of its element, and what it says it did.

use serde::{Deserialize, Serialize};

/// A point in an element's box, from its top-left corner, in CSS pixels.
#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Point {
    pub x: f64,
    pub y: f64,
}

/// What an action did.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Acted {
    /// What it acted on: `button "Sign in"`.
    pub what: String,
    /// The control that took it for an element that is hidden or covered by it.
    pub via: Option<String>,
    /// The page had replaced the element by an equal one, which was used.
    pub again: bool,
    /// Another page was loaded.
    pub navigated: bool,
}

/// As an answer names it: `button "Sign in"`, with how it was reached when that was not straight.
impl std::fmt::Display for Acted {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.what)?;
        if let Some(via) = &self.via {
            write!(f, " through {via}")?;
        }
        if self.again {
            f.write_str(" (the page had replaced it by an equal one)")?;
        }
        Ok(())
    }
}

/// What an action needs of its element besides being visible.
#[derive(Clone, Copy, Default, Serialize)]
pub(crate) struct Need {
    /// At the same place twice.
    pub(crate) still: bool,
    /// The pointer meets it.
    pub(crate) hit: bool,
    pub(crate) enabled: bool,
    /// Not read-only.
    pub(crate) editable: bool,
    /// Taken by its knob when it is a slider.
    pub(crate) thumb: bool,
    /// A part of it in view will do, and is the place then.
    pub(crate) part: bool,
}

impl Need {
    pub(crate) const CLICK: Need = Need {
        still: true,
        hit: true,
        enabled: true,
        editable: false,
        thumb: false,
        part: false,
    };
    pub(crate) const HOVER: Need = Need {
        enabled: false,
        ..Need::CLICK
    };
    pub(crate) const FIELD: Need = Need {
        still: false,
        hit: false,
        enabled: true,
        editable: true,
        thumb: false,
        part: false,
    };
    pub(crate) const CONTROL: Need = Need {
        editable: false,
        ..Need::FIELD
    };
    /// Only in view.
    pub(crate) const SEEN: Need = Need {
        enabled: false,
        ..Need::CONTROL
    };
    /// Under the wheel: scrolling it into view would undo what the wheel did before.
    pub(crate) const WHEEL: Need = Need {
        part: true,
        ..Need::SEEN
    };
}
