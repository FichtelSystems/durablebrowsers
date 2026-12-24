//! Pictures of the view, of the whole page, and of one element.

use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use tokio::time::Instant;

use crate::error::fail;
use crate::undo::Undo;
use crate::view::MAX_PIXELS;
use crate::{Error, Kind, Page, Result, cast, picture};

/// The widest picture, unless an agent asks for more: larger ones cost it more and show it nothing more.
pub const MAX_WIDTH: u32 = 1280;

/// How long a picture may take: a page that never draws is given up.
const DRAW: Duration = Duration::from_millis(if cfg!(test) { 4000 } else { 10_000 });
const STILL: Duration = Duration::from_millis(if cfg!(test) { 2_000 } else { 3_000 });

/// A part of the view, or of the page from its top, in CSS pixels.
#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Rect {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
}

/// A JPEG and what it shows.
#[derive(Clone, Debug)]
pub struct Shot {
    pub jpeg: Vec<u8>,
    /// In the picture's own pixels.
    pub width: u32,
    pub height: u32,
    /// Picture pixels for one CSS pixel.
    pub scale: f64,
    /// The element, or "view", "page", "clip".
    pub what: String,
    /// What an agent has to know about it, a line each: how it is scaled, that a part is missing, that
    /// something was still loading.
    pub notes: Vec<String>,
}

#[derive(Clone, Debug)]
pub struct ShotOptions<'a> {
    pub full_page: bool,
    /// An element alone.
    pub r: Option<&'a str>,
    /// Of the view, or with `full_page` of the page.
    pub clip: Option<Rect>,
    pub max_width: u32,
}

impl Default for ShotOptions<'_> {
    fn default() -> Self {
        ShotOptions {
            full_page: false,
            r: None,
            clip: None,
            max_width: MAX_WIDTH,
        }
    }
}

/// Where the view is on the page, in CSS pixels.
struct Metrics {
    view: Rect,
    page: (f64, f64),
}

impl Page {
    /// Takes a picture once the page is ready to be looked at.
    pub async fn screenshot(&self, o: &ShotOptions<'_>) -> Result<Shot> {
        if o.r.is_some() && (o.clip.is_some() || o.full_page) {
            fail!(
                Argument,
                "ref is a picture of its element alone: it takes no clip or fullPage"
            );
        }
        if let Some(c) = o.clip
            && !(c.x >= 0.0 && c.y >= 0.0 && c.width >= 1.0 && c.height >= 1.0)
        {
            fail!(
                Argument,
                "clip: x and y are 0 or more, width and height 1 or more"
            );
        }
        self.may_picture()?;
        self.within(DRAW, self.take(o)).await
    }

    /// The view as it is this moment, small and quick, without waiting for anything.
    pub async fn still(&self, width: u32) -> Result<Vec<u8>> {
        self.may_picture()?;
        let work = async {
            let at = self.metrics().await?;
            let own = at.view.width * self.viewport().scale;
            let scale = f64::from(width.clamp(64, MAX_WIDTH)) / own;
            self.capture(json!({
                "quality": 50,
                "optimizeForSpeed": true,
                "clip": clip(&at.view, scale.min(1.0)),
            }))
            .await
        };
        self.within(STILL, work).await
    }

    /// Refuses at once what [`capture`](Page::capture) would refuse: while a dialog holds the page or a
    /// secret is known to be seen.
    pub(crate) fn may_picture(&self) -> Result<()> {
        self.no_dialog()?;
        self.no_secret_shown()
    }

    async fn within<T>(&self, limit: Duration, work: impl Future<Output = Result<T>>) -> Result<T> {
        let end = Instant::now() + limit;
        match self
            .unless_dialog(tokio::time::timeout_at(end, work))
            .await?
        {
            Ok(done) => done,
            Err(_) => fail!(
                TimedOut,
                "the page drew no picture within {} s: a script keeps it busy, or it is hidden. browser_wait and take it again, or load it again with browser_navigate",
                limit.as_secs().max(1)
            ),
        }
    }

    async fn take(&self, o: &ShotOptions<'_>) -> Result<Shot> {
        let mut what = match o.r {
            Some(r) => Some(self.bring(r).await?),
            None => None,
        };
        let mut notes = Vec::new();
        let late = self.ready_to_look(o.full_page).await;
        let mut at = self.metrics().await?;
        let mut back = None;
        if o.full_page && (at.view.x > 0.0 || at.view.y > 0.0) {
            // What sticks to the view would lie over the middle of the page.
            back = Some(self.scroll_to_top(&at.view).await?);
            at = self.metrics().await?;
        }
        let on_page = |r: Rect| Rect {
            x: r.x + at.view.x,
            y: r.y + at.view.y,
            ..r
        };
        let area = match (o.r, o.clip) {
            (Some(r), _) => match self.place_of(r).await? {
                Some(place) => trim(on_page(place), at.page),
                None => fail!(
                    Hidden,
                    "{r} ({}) has no box to picture",
                    what.unwrap_or_default()
                ),
            },
            (None, Some(c)) => {
                what = Some("clip".into());
                trim(if o.full_page { c } else { on_page(c) }, at.page)
            }
            (None, None) if o.full_page => trim(
                Rect {
                    x: 0.0,
                    y: 0.0,
                    width: at.page.0,
                    height: at.page.1,
                },
                at.page,
            ),
            (None, None) => at.view,
        };
        if area.width < 1.0 || area.height < 1.0 {
            fail!(
                Argument,
                "that is outside of the page, which is {}x{} CSS pixels",
                at.page.0,
                at.page.1
            );
        }
        let shot = self
            .shoot(area, &at, o.max_width, o.full_page || o.clip.is_some())
            .await?;
        if let Some(back) = back {
            back.now().await;
        }
        let (width, height) = picture::size(&shot.0)?;
        let area = shot.1;
        let scale = f64::from(width) / area.width;
        if (scale - 1.0).abs() > 0.005 {
            notes.push(format!(
                "the picture is {width}x{height} of {}x{} CSS pixels: 1 of its pixels is {:.3}",
                area.width.round(),
                area.height.round(),
                1.0 / scale
            ));
        }
        notes.extend(shot.2);
        notes.extend(late);
        let kind = if o.full_page { "page" } else { "view" };
        Ok(Shot {
            jpeg: shot.0,
            width,
            height,
            scale,
            what: what.unwrap_or_else(|| kind.into()),
            notes,
        })
    }

    /// Pictures an area of the page: the JPEG, the area that is in it, and how to get the rest.
    async fn shoot(
        &self,
        mut area: Rect,
        at: &Metrics,
        max_width: u32,
        rest: bool,
    ) -> Result<(Vec<u8>, Rect, Option<String>)> {
        let device = self.viewport();
        // A phone shows a page that is wider than it smaller by this.
        let shrunk = f64::from(device.width) / at.view.width;
        // Picture pixels for one CSS pixel.
        let own = device.scale * shrunk;
        let mut density = own.min(f64::from(max_width.max(1)) / area.width);
        let mut quality = 80;
        if max_width <= MAX_WIDTH {
            // A phone's three pixels for one are nothing an agent can see.
            density = density.min(2.0 * shrunk);
            quality = 50;
        }
        let most = (MAX_PIXELS / density).floor();
        let mut part = None;
        if area.height > most {
            if rest {
                part = Some(cut(&area, most));
            }
            area.height = most;
        }
        let mut params = json!({"quality": quality});
        let whole_view = area == at.view;
        if !whole_view || density < own * 0.999 {
            params["clip"] = clip(&area, density / device.scale);
        }
        if !whole_view && !inside(&area, &at.view) {
            params["captureBeyondViewport"] = true.into();
        }
        Ok((self.capture(params).await?, area, part))
    }

    /// Asks the browser for a JPEG, and throws it away when a stored secret could be read on the page before
    /// or after it. The live picture does not show what this does to the view meanwhile.
    pub(crate) async fn capture(&self, mut params: Value) -> Result<Vec<u8>> {
        #[derive(Deserialize)]
        struct Taken {
            data: String,
        }
        let fills = self.secret_unseen().await?;
        let _hush = params.get("clip").map(|_| cast::hush(self));
        params["format"] = "jpeg".into();
        let taken: Taken = self
            .session()
            .call("Page.captureScreenshot", params)
            .await?;
        self.still_unseen(fills).await?;
        BASE64_STANDARD
            .decode(taken.data)
            .map_err(|e| Error::new(Kind::Browser, format!("the picture cannot be read: {e}")))
    }

    /// Where the view is on the page.
    pub(crate) async fn in_view(&self) -> Result<Rect> {
        Ok(self.metrics().await?.view)
    }

    async fn metrics(&self) -> Result<Metrics> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Layout {
            #[serde(default)]
            css_visual_viewport: Visual,
            #[serde(default)]
            css_content_size: Size,
        }
        #[derive(Default, Deserialize)]
        #[serde(rename_all = "camelCase", default)]
        struct Visual {
            page_x: f64,
            page_y: f64,
            client_width: f64,
            client_height: f64,
        }
        #[derive(Default, Deserialize)]
        struct Size {
            width: f64,
            height: f64,
        }
        let layout: Layout = self.session().call("Page.getLayoutMetrics", ()).await?;
        let seen = layout.css_visual_viewport;
        let device = self.viewport();
        // The visual viewport leaves the scrollbar out, which is in the picture; only a phone, which has none,
        // shows a page at another width than its own.
        let (width, height) = if device.mobile && seen.client_width >= 1.0 {
            (seen.client_width, seen.client_height)
        } else {
            (f64::from(device.width), f64::from(device.height))
        };
        Ok(Metrics {
            view: Rect {
                x: seen.page_x,
                y: seen.page_y,
                width,
                height,
            },
            page: (
                layout.css_content_size.width,
                layout.css_content_size.height,
            ),
        })
    }

    async fn scroll_to_top(&self, from: &Rect) -> Result<Undo> {
        let to = |x: f64, y: f64| format!("scrollTo({{left: {x}, top: {y}, behavior: 'instant'}})");
        let (page, back) = (self.clone(), to(from.x, from.y));
        let undo = Undo::new(async move {
            let _ = page
                .world("shot")
                .eval::<Value>(page.session(), "", &back)
                .await;
        });
        self.world("shot")
            .eval::<Value>(self.session(), "", &to(0.0, 0.0))
            .await?;
        Ok(undo)
    }
}

fn clip(area: &Rect, scale: f64) -> Value {
    json!({"x": area.x, "y": area.y, "width": area.width, "height": area.height, "scale": scale})
}

/// Says that the page goes on under a picture, and the call that shows it.
fn cut(area: &Rect, most: f64) -> String {
    let next = json!({
        "fullPage": true,
        "clip": {
            "x": area.x,
            "y": area.y + most,
            "width": area.width,
            "height": (area.height - most).min(most),
        },
    });
    format!(
        "a picture holds {most} CSS pixels of height, this one {} to {} of {}; the next part: browser_screenshot {next}",
        area.y,
        area.y + most,
        area.y + area.height
    )
}

/// What of an area is on the page, in whole pixels.
fn trim(area: Rect, page: (f64, f64)) -> Rect {
    let (x, y) = (area.x.floor().max(0.0), area.y.floor().max(0.0));
    let (mut right, mut bottom) = ((area.x + area.width).ceil(), (area.y + area.height).ceil());
    if page.0 > 0.0 && page.1 > 0.0 {
        right = right.min(page.0);
        bottom = bottom.min(page.1);
    }
    Rect {
        x,
        y,
        width: right - x,
        height: bottom - y,
    }
}

fn inside(area: &Rect, view: &Rect) -> bool {
    area.x >= view.x
        && area.y >= view.y
        && area.x + area.width <= view.x + view.width
        && area.y + area.height <= view.y + view.height
}
