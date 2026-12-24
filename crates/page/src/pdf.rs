//! A PDF's pages, as text and as pictures. Chrome has the bytes and draws the pages; its viewer gives no text
//! of its own, so that is read from the bytes.

use std::sync::Arc;
use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use image::RgbImage;
use serde::Deserialize;
use serde_json::json;
use tokio::time::Instant;

use crate::error::fail;
use crate::pdf_text::{self, MAX_BYTES};
use crate::render::Site;
use crate::secret::Book;
use crate::shot::Rect;
use crate::undo::Undo;
use crate::{
    Error, Files, Kind, Page, PdfPage, Result, ShotOptions, Tabs, Viewport, intercept, picture,
};

/// The most pages pictured in one call.
const PICTURES: usize = 4;
/// How wide a page is drawn, and how much the viewer needs around it.
const WIDTH: u32 = 900;
const AROUND: f64 = 260.0;
/// How long the viewer may take for a page.
const DRAW: Duration = Duration::from_secs(10);

/// Where a PDF is.
pub enum PdfFrom<'a> {
    /// The selected tab shows it.
    Tab,
    Url(&'a str),
    /// The id of a download.
    Download(&'a str),
}

pub struct Pdf {
    /// Empty for an encrypted one.
    pub pages: Vec<PdfPage>,
    pub encrypted: bool,
    /// The pages asked for as pictures, by their number from 1.
    pub pictures: Vec<(usize, Vec<u8>)>,
    /// In bytes.
    pub size: usize,
}

/// Which pages to picture, once it is known how many there are (0 for an encrypted file).
type Choice<'a> = &'a (dyn Fn(usize) -> Result<Vec<usize>> + Send + Sync);

impl Tabs {
    /// Reads a PDF. An encrypted one has no text, but its pages are drawn when they are asked for.
    pub async fn pdf(&self, from: PdfFrom<'_>, pictures: Option<Choice<'_>>) -> Result<Pdf> {
        let data = match from {
            PdfFrom::Tab => self.selected().shown_pdf().await?,
            PdfFrom::Url(url) => self.fetch_pdf(url).await?,
            PdfFrom::Download(id) => self.downloaded(id, MAX_BYTES as u64).await?,
        };
        if data.len() > MAX_BYTES {
            fail!(
                Refused,
                "the PDF is larger than {} MB, the most that is read",
                MAX_BYTES >> 20
            );
        }
        if !is_pdf(&data) {
            fail!(Argument, "that file is no PDF");
        }
        let data = Arc::new(data);
        let bytes = data.clone();
        let read = picture::aside(move || Ok(pdf_text::read(&bytes))).await?;
        let (mut pages, encrypted) = match read {
            Ok(pages) => (pages, false),
            Err(e) if e.kind == Kind::Refused => (Vec::new(), true),
            Err(e) => return Err(e),
        };
        let size = data.len();
        let mut drawn = Vec::new();
        if let Some(choose) = pictures {
            let wanted = choose(pages.len())?;
            if wanted.len() > PICTURES {
                fail!(
                    Argument,
                    "pictures: at most {PICTURES} pages a call; name them with pages"
                );
            }
            no_secret_on(&self.0.book, &pages, &wanted)?;
            let data = Arc::try_unwrap(data).unwrap_or_else(|shared| shared.to_vec());
            drawn = self.draw_pdf(data, &wanted, &pages).await?;
        }
        // Whole pages: whoever cuts them would cut a secret in pieces that no mask knows.
        for page in &mut pages {
            page.text = self.0.book.scrub(&page.text);
        }
        Ok(Pdf {
            pages,
            encrypted,
            pictures: drawn,
            size,
        })
    }

    async fn fetch_pdf(&self, url: &str) -> Result<Vec<u8>> {
        let (page, close) = self.scratch().await?;
        let fetched = async {
            page.navigate(url).await?;
            page.shown_pdf().await.map_err(|e| match e.kind {
                Kind::NotFound => Error::new(
                    Kind::NotFound,
                    "the address shows no PDF in a tab; one that is sent as a download is in browser_downloads: give its id as download",
                ),
                _ => e,
            })
        }
        .await;
        close.now().await;
        fetched
    }

    /// A tab for a step of our own, and what closes it again.
    async fn scratch(&self) -> Result<(Page, Undo)> {
        let (id, page) = self.open_empty().await?;
        let tabs = self.clone();
        let close = Undo::new(async move {
            let _ = tabs.close(&id).await;
        });
        Ok((page, close))
    }

    /// Shows the file from memory in a tab of its own, and cuts each page out of Chrome's viewer.
    async fn draw_pdf(
        &self,
        data: Vec<u8>,
        wanted: &[usize],
        sizes: &[PdfPage],
    ) -> Result<Vec<(usize, Vec<u8>)>> {
        const NAME: &str = "document.pdf";
        let site = Arc::new(Site::new(Files::from([(NAME.into(), data)])));
        let (page, close) = self.scratch().await?;
        let drawn = async {
            page.parts().intercept.lock().site = Some(site.clone());
            intercept::apply(&page).await?;
            let mut drawn = Vec::with_capacity(wanted.len());
            for &number in wanted {
                let size = number.checked_sub(1).and_then(|i| sizes.get(i));
                let ratio = match size {
                    Some(size) if size.width > 0.0 && size.height > 0.0 => size.height / size.width,
                    _ => 842.0 / 595.0,
                };
                let height = (f64::from(WIDTH) * ratio + AROUND).clamp(100.0, 4000.0);
                page.set_viewport(&Viewport {
                    width: WIDTH,
                    height: height as u32,
                    ..Viewport::default()
                })
                .await?;
                // The viewer reads the page from the address when it loads, not when it changes.
                page.navigate("about:blank").await?;
                let address = site.address(NAME);
                page.navigate(&format!("{address}#page={number}&toolbar=0&navpanes=0"))
                    .await?;
                drawn.push((number, page.drawn_page().await?));
            }
            Ok(drawn)
        }
        .await;
        close.now().await;
        drawn
    }
}

impl Page {
    /// The bytes of the PDF that the tab shows, as Chrome has them: no server is asked again.
    async fn shown_pdf(&self) -> Result<Vec<u8>> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Tree {
            frame_tree: Node,
        }
        #[derive(Deserialize)]
        struct Node {
            frame: Frame,
        }
        #[derive(Deserialize)]
        struct Frame {
            id: String,
            url: String,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Content {
            content: String,
            base64_encoded: bool,
        }
        let none = || {
            Error::new(
                Kind::NotFound,
                "the tab shows no PDF: give its url, or a download's id",
            )
        };
        let tree: Tree = self.session().call("Page.getFrameTree", ()).await?;
        let frame = tree.frame_tree.frame;
        let content: cdp::Result<Content> = self
            .session()
            .call(
                "Page.getResourceContent",
                json!({"frameId": frame.id, "url": frame.url}),
            )
            .await;
        let content = match content {
            Ok(content) => content,
            Err(e) if e.is_lost() => return Err(e.into()),
            Err(_) => return Err(none()),
        };
        let data = if content.base64_encoded {
            BASE64_STANDARD
                .decode(content.content)
                .map_err(|_| none())?
        } else {
            content.content.into_bytes()
        };
        if is_pdf(&data) { Ok(data) } else { Err(none()) }
    }

    /// Waits until the viewer stands still, then cuts the page out of it.
    async fn drawn_page(&self) -> Result<Vec<u8>> {
        let end = Instant::now() + DRAW;
        let options = ShotOptions::default();
        let mut last = Vec::new();
        loop {
            tokio::time::sleep(Duration::from_millis(250)).await;
            let shot = self.screenshot(&options).await?;
            let still = shot.jpeg == last || Instant::now() > end;
            last = shot.jpeg;
            // The ground alone stands still as well, before the page is drawn on it.
            let seen = last.clone();
            let place =
                picture::aside(move || Ok(page_on_ground(&picture::decode(&seen)?))).await?;
            match place {
                Some(clip) if still => {
                    let options = ShotOptions {
                        clip: Some(clip),
                        ..ShotOptions::default()
                    };
                    return Ok(self.screenshot(&options).await?.jpeg);
                }
                None if Instant::now() > end => return Ok(last),
                _ => {}
            }
        }
    }
}

/// Chrome's viewer does not say what it shows, so its pages are known by their text.
fn no_secret_on(book: &Book, pages: &[PdfPage], wanted: &[usize]) -> Result<()> {
    let shows = |n: &&usize| {
        let page = n.checked_sub(1).and_then(|i| pages.get(i));
        page.is_some_and(|page| book.has_stored(&page.text))
    };
    if let Some(n) = wanted.iter().find(shows) {
        fail!(
            Refused,
            "page {n} of the PDF shows a stored secret, so there is no picture of it: name other pages with pages, or read it without pictures"
        );
    }
    Ok(())
}

fn is_pdf(data: &[u8]) -> bool {
    let head = &data[..data.len().min(1024)];
    head.windows(5).any(|w| w == b"%PDF-")
}

/// The page on the viewer's ground, which is what is at the left edge: the longest run of anything else
/// across the middle, then the longest one down the page's left margin.
fn page_on_ground(picture: &RgbImage) -> Option<Rect> {
    let (width, height) = picture.dimensions();
    let ground = picture.get_pixel(0, height / 2).0;
    let paper = |x: u32, y: u32| {
        let here = picture.get_pixel(x.min(width - 1), y).0;
        here.iter().zip(ground).any(|(a, b)| a.abs_diff(b) > 30)
    };
    let longest = |n: u32, paper: &dyn Fn(u32) -> bool| {
        let (mut best, mut start) = ((0, 0), None);
        for i in 0..=n {
            if i < n && paper(i) {
                start.get_or_insert(i);
            } else if let Some(from) = start.take()
                && i - from > best.1
            {
                best = (from, i - from);
            }
        }
        best
    };
    let (x, wide) = longest(width, &|i| paper(i, height / 2));
    if wide < width / 3 {
        return None;
    }
    let (y, high) = longest(height, &|i| paper(x + 2, i));
    (high >= height / 3).then(|| Rect {
        x: x.into(),
        y: y.into(),
        width: wide.into(),
        height: high.into(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use image::Rgb;

    #[test]
    fn the_page_is_found_on_the_viewers_ground() {
        let mut picture = RgbImage::from_pixel(900, 1500, Rgb([40, 40, 40]));
        for (x, y) in (100..800).flat_map(|x| (20..1000).map(move |y| (x, y))) {
            // A page may be as dark as this.
            let colour = if y > 500 { [200, 0, 0] } else { [255; 3] };
            picture.put_pixel(x, y, Rgb(colour));
        }
        let found = page_on_ground(&picture).unwrap();
        assert_eq!(
            (found.x, found.y, found.width, found.height),
            (100.0, 20.0, 700.0, 980.0)
        );
        let empty = RgbImage::from_pixel(900, 1500, Rgb([40, 40, 40]));
        assert!(page_on_ground(&empty).is_none());
    }

    #[tokio::test]
    async fn a_pdf_gives_a_secret_in_no_piece_and_in_no_picture() {
        let (site, tabs) = crate::testing::tabbed().await;
        let text = "BT /F1 12 Tf 72 720 Td (The code is Zq8Kp2Wm7) Tj ET";
        let page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 600 800]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>";
        let file = format!(
            "%PDF-1.7\n1 0 obj <</Type/Catalog/Pages 2 0 R>> endobj\n2 0 obj <</Type/Pages/Kids[3 0 R]/Count 1>> endobj\n3 0 obj {page} endobj\n4 0 obj <</Length {}>> stream\n{text}\nendstream endobj\n5 0 obj <</Type/Font/Subtype/Type1/BaseFont/Helvetica>> endobj\n",
            text.len()
        );
        site.fake.on(
            "Page.getResourceContent",
            move |_| json!({"content": BASE64_STANDARD.encode(&file), "base64Encoded": true}),
        );
        let read = tabs.pdf(PdfFrom::Tab, None).await.unwrap();
        assert_eq!(read.pages[0].text, "The code is Zq8Kp2Wm7");
        tabs.0.book.hold_stored("Zq8Kp2Wm7");
        let read = tabs.pdf(PdfFrom::Tab, None).await.unwrap();
        assert_eq!(read.pages[0].text, "The code is ••••");
        let first = |_| Ok(vec![1]);
        let e = tabs.pdf(PdfFrom::Tab, Some(&first)).await.err().unwrap();
        assert!(
            e.kind == Kind::Refused && e.text.contains("page 1 of the PDF"),
            "{e}"
        );
    }

    #[test]
    fn a_pdf_is_known_by_its_head() {
        assert!(is_pdf(b"\r\n%PDF-1.7 ...") && !is_pdf(b"<html>") && !is_pdf(b""));
    }
}
