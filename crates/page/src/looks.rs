//! One page at several sizes in one picture. The page's own size never changes.

use std::time::Duration;

use serde::Deserialize;

use crate::error::fail;
use crate::sheet::{Tile, sheet};
use crate::undo::Undo;
use crate::{MAX_WIDTH, Page, Result, Shot, ShotOptions, Viewport, cast, picture};

/// How long a page gets to lay itself out at another size.
const SETTLE: Duration = Duration::from_millis(if cfg!(test) { 1 } else { 300 });
/// The most sizes in one picture.
const MOST: usize = 6;

/// A size to look at a page in, and the label it goes under.
pub struct Look {
    pub label: String,
    pub view: Viewport,
}

impl Page {
    /// Pictures the page at each size, the whole of it with `full_page`, side by side in one sheet.
    pub async fn looks(&self, looks: &[Look], full_page: bool) -> Result<Shot> {
        if looks.is_empty() || looks.len() > MOST {
            fail!(Argument, "1 to {MOST} devices in one picture");
        }
        for look in looks {
            look.view.check().map_err(|e| e.during(&look.label))?;
        }
        self.may_picture()?;
        let _hush = cast::hush(self);
        let was = self.viewport();
        let page = self.clone();
        let own = was.clone();
        let back = Undo::new(async move {
            *page.0.view.lock() = own.clone();
            let _ = page.show_at(&own).await;
        });
        let mut tiles = Vec::with_capacity(looks.len());
        let mut notes = Vec::new();
        for look in looks {
            let during = |e: crate::Error| e.during(&look.label);
            self.show_at(&look.view).await.map_err(during)?;
            // The picture is measured by the size it is taken at; `back` holds the page's own.
            *self.0.view.lock() = look.view.clone();
            tokio::time::sleep(SETTLE).await;
            let options = ShotOptions {
                full_page,
                max_width: MAX_WIDTH,
                ..ShotOptions::default()
            };
            let shot = self.screenshot(&options).await.map_err(during)?;
            // How each is scaled says nothing about the sheet.
            let scaled = usize::from((shot.scale - 1.0).abs() > 0.005);
            notes.extend(
                shot.notes
                    .into_iter()
                    .skip(scaled)
                    .map(|note| format!("{}: {note}", look.label)),
            );
            tiles.push(Tile {
                label: look.label.clone(),
                width: look.view.width,
                jpeg: shot.jpeg,
            });
        }
        back.now().await;
        let jpeg = picture::aside(move || sheet(&tiles)).await?;
        let (width, height) = picture::size(&jpeg)?;
        Ok(Shot {
            jpeg,
            width,
            height,
            scale: 1.0,
            what: format!(
                "{} sizes, the page is back at {}x{}",
                looks.len(),
                was.width,
                was.height
            ),
            notes,
        })
    }

    /// What the page itself says its size is, in CSS pixels, a scrollbar included.
    pub async fn size(&self) -> Result<(u32, u32)> {
        #[derive(Deserialize)]
        struct Size {
            w: f64,
            h: f64,
        }
        let size: Size = self
            .world("size")
            .eval(self.session(), "", "({w: innerWidth, h: innerHeight})")
            .await?;
        Ok((size.w.round() as u32, size.h.round() as u32))
    }
}
