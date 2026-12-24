//! The small pictures of a watch.

use std::time::Duration;

use serde_json::json;

use crate::error::fail;
use crate::{Page, Result};

/// How wide they are at most.
const WIDTH: f64 = 640.0;

impl Page {
    /// Pictures the view, or what of an element is in it. Says how wide that is in CSS pixels, and whether it
    /// is the element.
    pub(super) async fn watch_shot(&self, r: Option<&str>) -> Result<(Vec<u8>, u32, bool)> {
        self.may_picture()?;
        let view = self.in_view().await?;
        let mut area = view;
        let mut boxed = false;
        if let Some(r) = r
            && let Ok(Some(place)) = self.place_of(r).await
        {
            let (left, top) = (place.x.max(0.0), place.y.max(0.0));
            let right = (place.x + place.width).min(view.width);
            let bottom = (place.y + place.height).min(view.height);
            if right - left >= 1.0 && bottom - top >= 1.0 {
                area.x += left;
                area.y += top;
                area.width = right - left;
                area.height = bottom - top;
                boxed = true;
            }
        }
        let own = area.width * self.viewport().scale;
        let jpeg = self.capture(json!({
            "quality": 60,
            "optimizeForSpeed": true,
            "clip": {
                "x": area.x, "y": area.y, "width": area.width, "height": area.height,
                "scale": (WIDTH / own).min(1.0),
            },
        }));
        let limit = Duration::from_secs(10);
        match self
            .unless_dialog(tokio::time::timeout(limit, jpeg))
            .await?
        {
            Ok(jpeg) => Ok((jpeg?, area.width.round() as u32, boxed)),
            Err(_) => fail!(TimedOut, "the page drew no picture within 10 s"),
        }
    }
}
