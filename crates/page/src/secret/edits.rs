//! Actions that would leave or take a part of a stored secret, which no mask knows. Which fields hold one is
//! read from the page: it may have put the text into another field, or brought an old document back.

use serde::Deserialize;
use serde_json::json;

use crate::act::{Act, Spot, script};
use crate::error::fail;
use crate::keys::Chord;
use crate::world::Object;
use crate::{Page, Result};

const TOUCHED: &str = script!("touched.js");

/// What an action at an element touches.
#[derive(Deserialize)]
struct Touched {
    texts: Vec<String>,
    /// More than could be read.
    beyond: bool,
    field: bool,
    /// The field takes more than one line.
    lines: bool,
    number: bool,
    filled: bool,
}

impl Touched {
    fn may_have_stored(&self, page: &Page) -> bool {
        let book = page.book();
        self.beyond || self.texts.iter().any(|text| book.has_stored_or_name(text))
    }
}

impl Act {
    async fn touched(&self, on: &Object, how: &str) -> Result<Touched> {
        self.timely(self.world.call(on, TOUCHED, &[how.into()]))
            .await
    }

    /// Refuses a key that would change a stored secret, copy a part of it or bring one back.
    pub(crate) async fn may_press(&self, chord: &Chord) -> Result<()> {
        let page = &self.page;
        if !page.secret_filled() || !chord.may_edit() {
            return Ok(());
        }
        let Some(focused) = self.timely(self.focused()).await? else {
            fail!(
                Refused,
                "a stored secret was filled in this browser, and which field has the focus could not be read: click the field first with browser_click, or browser_type with clear: true puts a text into it"
            );
        };
        let how = if chord.copies() { "copy" } else { "key" };
        let touched = self.touched(&focused.object, how).await?;
        if chord.undoes() && (touched.filled || touched.beyond) {
            fail!(
                Refused,
                "an undo could bring back the stored secret that was filled on this page, or a part of it: browser_type with clear: true gives a field another text, and browser_fill_secret fills the secret again"
            );
        }
        let edits = chord.edits(touched.lines, touched.number);
        let known = page.has_secret_at(focused.session(), focused.node);
        if edits && (known || touched.may_have_stored(page)) {
            fail!(
                Refused,
                "the field with the focus or what is selected holds a stored secret, of which no part is changed or copied: browser_type with clear: true replaces what the field holds, and browser_fill_secret fills it again"
            );
        }
        Ok(())
    }

    /// Refuses a drag that would take a part of a stored secret along.
    pub(crate) async fn may_drag(&self, r: &str, spot: &Spot) -> Result<()> {
        self.may_be_dragged(r, spot, "drag").await
    }

    /// Refuses a drop that would cut a stored secret in two.
    pub(crate) async fn may_drop(&self, r: &str, spot: &Spot) -> Result<()> {
        self.may_be_dragged(r, spot, "drop").await
    }

    async fn may_be_dragged(&self, r: &str, spot: &Spot, how: &str) -> Result<()> {
        let page = &self.page;
        if !page.secret_filled() {
            return Ok(());
        }
        let what = &spot.element.what;
        let touched = self.touched(&spot.object, how).await?;
        if touched.beyond {
            fail!(
                Refused,
                "{r} ({what}) is a frame, and a stored secret was filled in this browser: give the ref of the element in the frame"
            );
        }
        if page.holds_secret(&spot.element) || touched.may_have_stored(page) {
            fail!(
                Refused,
                "{r} ({what}) holds a stored secret, of which no part is moved and into which nothing is dropped: browser_type with clear: true replaces it, and browser_fill_secret fills it again"
            );
        }
        Ok(())
    }

    /// [`may_drop`](Act::may_drop) for a place in the tab's view, where what the browser drags is let go.
    pub(crate) async fn may_drop_at(&self, x: f64, y: f64) -> Result<()> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Found {
            backend_node_id: i64,
            #[serde(default)]
            frame_id: String,
        }
        let page = &self.page;
        if !page.secret_filled() {
            return Ok(());
        }
        let under = async {
            let view = page.in_view().await?;
            let place = json!({"x": (view.x + x).round(), "y": (view.y + y).round()});
            let session = page.session();
            let found: Found = session.call("DOM.getNodeForLocation", place).await?;
            let on = self
                .world
                .node(session, &found.frame_id, found.backend_node_id);
            Ok((on.await?, found.backend_node_id))
        };
        let (on, node) = self.timely(under).await?;
        let known = page.has_secret_at(page.session().id(), node);
        if known || self.touched(&on, "drop").await?.may_have_stored(page) {
            fail!(
                Refused,
                "the drag would end over a field that may hold a stored secret, into which nothing is dropped: give to, the ref of another element"
            );
        }
        Ok(())
    }

    /// Refuses the middle button on a field: some systems paste there what was selected last.
    pub(crate) async fn may_paste(&self, r: &str, spot: &Spot) -> Result<()> {
        if !self.page.secret_filled() {
            return Ok(());
        }
        let touched = self.touched(&spot.object, "drop").await?;
        if touched.field || touched.beyond {
            fail!(
                Refused,
                "{r} ({}) takes text, and the middle button may paste a part of a stored secret into it: click it with the left button, and browser_type puts a text into it",
                spot.element.what
            );
        }
        Ok(())
    }
}
