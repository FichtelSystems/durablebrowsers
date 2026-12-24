//! Back, forward and loaded again, as the buttons of a browser do it.

use serde::Deserialize;
use serde_json::json;

use crate::error::fail;
use crate::{Page, Result};

/// A step in a tab's history.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Way {
    Back,
    Forward,
    /// The same page anew.
    Reload,
}

impl std::str::FromStr for Way {
    type Err = ();

    fn from_str(text: &str) -> std::result::Result<Way, ()> {
        match text.trim().to_ascii_lowercase().as_str() {
            "back" => Ok(Way::Back),
            "forward" => Ok(Way::Forward),
            "reload" | "refresh" => Ok(Way::Reload),
            _ => Err(()),
        }
    }
}

impl Page {
    /// Goes a step in the tab's history and waits for the page.
    pub async fn go(&self, way: Way) -> Result<()> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct History {
            current_index: usize,
            entries: Vec<Entry>,
        }
        #[derive(Deserialize)]
        struct Entry {
            id: i64,
        }
        self.no_dialog()?;
        self.freed().await?;
        let starts = self.starts();
        let (method, params) = match way {
            Way::Reload => ("Page.reload", json!({})),
            _ => {
                let history: History = self.session().call("Page.getNavigationHistory", ()).await?;
                let at = match way {
                    Way::Back => history.current_index.checked_sub(1),
                    _ => history.current_index.checked_add(1),
                };
                let Some(entry) = at.and_then(|at| history.entries.get(at)) else {
                    let end = if way == Way::Back { "before" } else { "after" };
                    fail!(NotFound, "this tab has no page {end} the one it shows");
                };
                ("Page.navigateToHistoryEntry", json!({"entryId": entry.id}))
            }
        };
        self.unless_dialog(self.session().tell(method, params))
            .await??;
        self.settle(starts).await;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::Kind;
    use crate::testing::site;

    #[tokio::test]
    async fn a_step_back_goes_to_the_page_before() {
        let site = site().await;
        site.fake.on("Page.getNavigationHistory", |_| {
            json!({"currentIndex": 1, "entries": [{"id": 7, "url": "a"}, {"id": 9, "url": "b"}]})
        });
        site.page.go("Back".parse().unwrap()).await.unwrap();
        let went = site.fake.calls_of("Page.navigateToHistoryEntry");
        assert_eq!(went, [json!({"entryId": 7})]);
        let e = site.page.go(Way::Forward).await.unwrap_err();
        assert_eq!(e.kind, Kind::NotFound);
        site.page.go(Way::Reload).await.unwrap();
        assert_eq!(site.fake.calls_of("Page.reload").len(), 1);
    }
}
