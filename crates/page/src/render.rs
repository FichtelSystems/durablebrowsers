//! Files shown as a page without a server: a tab of their own asks for them at an origin that exists nowhere
//! else, and is answered from memory. Nothing that was not given can be reached there.

use std::collections::HashMap;
use std::sync::Arc;
use std::time::Duration;

use crate::error::fail;
use crate::{MAX_WIDTH, Page, Result, Shot, ShotOptions, Tabs, intercept};

mod files;
mod trouble;

pub(crate) use files::Site;
pub use files::{Files, folder};
use trouble::Trouble;

const MAX_DELAY: Duration = Duration::from_secs(10);

#[derive(Default)]
pub(crate) struct State {
    /// The tab is for files of ours: its size is its own.
    pub(crate) own: bool,
}

/// The tab is let go, and with it the files.
pub(crate) fn detached(page: &Page) {
    page.parts().intercept.lock().site = None;
}

/// What to show, and how.
pub struct Render {
    pub files: Files,
    /// "" is index.html.
    pub entry: String,
    /// The size of the tab, the selected one's where it is `None`.
    pub width: Option<u32>,
    pub height: Option<u32>,
    pub full_page: bool,
    /// How long after the load the picture is taken.
    pub delay: Duration,
    /// Leaves the tab open and selected.
    pub keep: bool,
    pub max_width: u32,
}

impl Default for Render {
    fn default() -> Render {
        Render {
            files: HashMap::new(),
            entry: String::new(),
            width: None,
            height: None,
            full_page: false,
            delay: Duration::ZERO,
            keep: false,
            max_width: MAX_WIDTH,
        }
    }
}

/// What came of it.
pub struct Rendered {
    pub shot: Shot,
    pub title: String,
    /// A remark about the load.
    pub note: Option<String>,
    /// What the page logged as an error or threw, the first few.
    pub errors: Vec<String>,
    /// Requests that failed: a file that was not given as `/img/a.png: 404, not among the files`.
    pub failed: Vec<String>,
    /// The kept tab.
    pub tab: Option<String>,
}

impl Tabs {
    /// Shows files in a new tab, pictures it, and closes it unless it is to be kept.
    pub async fn render(&self, what: Render) -> Result<Rendered> {
        let entry = match what.entry.as_str() {
            "" => "index.html",
            entry => entry,
        };
        files::check(&what.files, entry)?;
        if what.delay > MAX_DELAY {
            fail!(Argument, "delay is 0 to {} ms", MAX_DELAY.as_millis());
        }
        let mut view = self.selected().viewport();
        view.width = what.width.unwrap_or(view.width);
        view.height = what.height.unwrap_or(view.height);
        view.check()?;

        let site = Arc::new(Site::new(what.files));
        let address = site.address(entry);
        let (id, page) = self.open_empty().await?;
        let tabs = self.clone();
        let closed = id.clone();
        let close = crate::undo::Undo::new(async move {
            let _ = tabs.close(&closed).await;
        });
        let shown = async {
            if view != page.viewport() {
                page.set_viewport(&view).await?;
            }
            let trouble = Trouble::follow(&page).await?;
            page.parts().intercept.lock().site = Some(site.clone());
            intercept::apply(&page).await?;
            let note = page.navigate(&address).await?;
            if !what.delay.is_zero() {
                tokio::time::sleep(what.delay).await;
            }
            let options = ShotOptions {
                full_page: what.full_page,
                max_width: what.max_width,
                ..ShotOptions::default()
            };
            let shot = page.screenshot(&options).await?;
            let (_, title) = page.info().await?;
            let (errors, failed) = trouble.tell(&page, &site);
            Ok(Rendered {
                shot,
                title,
                note,
                errors,
                failed,
                tab: None,
            })
        }
        .await;
        match shown {
            Ok(rendered) if what.keep => {
                close.forget();
                Ok(Rendered {
                    tab: Some(id),
                    ..rendered
                })
            }
            shown => {
                close.now().await;
                shown
            }
        }
    }
}
