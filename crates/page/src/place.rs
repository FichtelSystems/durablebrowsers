//! Where an element is, for what looks at it.

use serde::Deserialize;
use serde_json::json;

use crate::frames::Frame;
use crate::shot::Rect;
use crate::world::gone;
use crate::{Page, Result};

impl Page {
    /// Where a ref's element is in the view, in CSS pixels: the box around all of its boxes. `None` when it
    /// has none.
    pub(crate) async fn place_of(&self, r: &str) -> Result<Option<Rect>> {
        let element = self.element(r)?;
        let Some(mut place) = boxes(&element.frame, element.node).await? else {
            return Ok(None);
        };
        let mut frame = element.frame;
        while let Some((parent, holder)) = frame.parent.clone() {
            if frame.remote
                && let Some(at) = boxes(&parent, holder).await?
            {
                place.x += at.x;
                place.y += at.y;
            }
            frame = parent;
        }
        Ok(Some(place))
    }

    /// Scrolls a ref's element into the view, and says what it is.
    pub(crate) async fn bring(&self, r: &str) -> Result<String> {
        let element = self.element(r)?;
        element
            .frame
            .session
            .tell(
                "DOM.scrollIntoViewIfNeeded",
                json!({"backendNodeId": element.node}),
            )
            .await
            .map_err(|e| gone(r, &element, e.into()))?;
        Ok(element.what)
    }
}

async fn boxes(frame: &Frame, node: i64) -> Result<Option<Rect>> {
    #[derive(Deserialize)]
    struct Quads {
        #[serde(default)]
        quads: Vec<Vec<f64>>,
    }
    let quads: Quads = match frame
        .session
        .call("DOM.getContentQuads", json!({"backendNodeId": node}))
        .await
    {
        Ok(quads) => quads,
        Err(e) if e.says("Could not compute content quads") => return Ok(None),
        Err(e) => return Err(e.into()),
    };
    let side = |from: usize| {
        let along = quads
            .quads
            .iter()
            .flat_map(|q| q.iter().skip(from).step_by(2));
        along.fold((f64::INFINITY, f64::NEG_INFINITY), |(low, high), v| {
            (low.min(*v), high.max(*v))
        })
    };
    let ((left, right), (top, bottom)) = (side(0), side(1));
    if !(left.is_finite() && top.is_finite()) {
        return Ok(None);
    }
    let place = Rect {
        x: left,
        y: top,
        width: right - left,
        height: bottom - top,
    };
    Ok((place.width >= 1.0 && place.height >= 1.0).then_some(place))
}
