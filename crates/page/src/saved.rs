//! What a session's tabs come back to after it slept: address, scroll position, `sessionStorage`.

use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

use crate::load::NAVIGATE;
use crate::storage::origin_of;
use crate::tabs::{MAX_TABS, Tabs};
use crate::{Page, clean};

/// The most `sessionStorage` that is kept of a tab, keys and values together.
pub(crate) const MAX_STORAGE: usize = 256 << 10;
/// How long one tab may take to say what it shows.
const ANSWER: Duration = Duration::from_millis(if cfg!(test) { 100 } else { 2000 });
/// How long after a load would have been given up the script that brings the storage back still writes.
const LATE: Duration = Duration::from_secs(5);

const READ: &str = r"(() => {
  const out = { x: scrollX, y: scrollY, origin: location.origin, items: [] }
  try {
    for (let i = 0; i < sessionStorage.length; i++) {
      const key = sessionStorage.key(i)
      out.items.push([key, sessionStorage.getItem(key)])
    }
  } catch {}
  return out
})()";

/// The tabs of a session that sleeps.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Saved {
    pub tabs: Vec<SavedTab>,
    /// Which of them was selected.
    pub selected: usize,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SavedTab {
    pub id: String,
    pub url: String,
    pub title: String,
    pub scroll_x: f64,
    pub scroll_y: f64,
    /// The page's origin, whose storage it is; empty for a page without one.
    pub origin: String,
    /// `sessionStorage`, in the page's order.
    pub storage: Vec<(String, String)>,
    /// How many values were not kept: too large, or with a stored secret in them.
    pub unkept: usize,
}

impl SavedTab {
    fn is_blank(&self) -> bool {
        self.url.is_empty() || self.url == "about:blank"
    }

    /// Takes over what was known of the tab, as far as it is still of the page it shows.
    fn as_known(&mut self, known: &SavedTab) {
        if known.url == self.url {
            (self.scroll_x, self.scroll_y) = (known.scroll_x, known.scroll_y);
        }
        if origin_of(&self.url).is_some_and(|origin| origin == known.origin) {
            self.origin.clone_from(&known.origin);
            self.storage.clone_from(&known.storage);
            self.unkept = known.unkept;
        }
    }
}

impl Page {
    /// What the page does not answer stays as it is `known`; `None` when nothing is.
    async fn save(&self, known: Option<&SavedTab>) -> Option<SavedTab> {
        #[derive(Deserialize)]
        struct Read {
            x: f64,
            y: f64,
            origin: String,
            items: Vec<(String, String)>,
        }
        // The address is loaded again: a masked one would be a wrong one. The title is only shown.
        let info = tokio::time::timeout(ANSWER, self.raw_info()).await;
        let Ok(Ok((url, title))) = info else {
            return known.filter(|_| !self.is_gone()).cloned();
        };
        let mut tab = SavedTab {
            id: self.tab(),
            url: self.unstored(url),
            title: self.scrub(&title),
            ..SavedTab::default()
        };
        let world = self.world("save");
        let read = async {
            // A page stopped in a dialog answers nothing.
            self.no_dialog()?;
            world.eval::<Read>(self.session(), "", READ).await
        };
        // A page whose script hangs still has its address.
        let read = tokio::time::timeout(ANSWER, read).await;
        if !matches!(read, Ok(Ok(_)))
            && let Some(known) = known
        {
            tab.as_known(known);
        }
        if let Ok(Ok(read)) = read {
            (tab.scroll_x, tab.scroll_y) = (read.x, read.y);
            if !matches!(read.origin.as_str(), "" | "null") {
                tab.origin = read.origin;
                // A stored secret stays off the disk, and a masked value would be a wrong one.
                let book = self.book();
                let secret = |(key, value): &(String, String)| {
                    book.has_stored(key) || book.has_stored(value)
                };
                let (held, items): (Vec<_>, Vec<_>) = read.items.into_iter().partition(secret);
                (tab.storage, tab.unkept) = fitting(items, MAX_STORAGE);
                tab.unkept += held.len();
            }
        }
        Some(tab)
    }

    /// An address without the part that holds a stored secret, which stays off the disk.
    fn unstored(&self, mut url: String) -> String {
        for end in [&['?', '#'][..], &['/']] {
            if !self.book().has_stored(&url) {
                return url;
            }
            let Some(host) = url.find("//").map(|at| at + 2) else {
                break;
            };
            if let Some(at) = url[host..].find(end) {
                url.truncate(host + at);
            }
        }
        if self.book().has_stored(&url) {
            url.clear();
        }
        url
    }

    /// Loads what was saved: the storage first, then the page, then its place. A remark says what is not as
    /// it was.
    async fn restore(&self, tab: &SavedTab) -> Option<String> {
        if tab.is_blank() {
            return None;
        }
        let shown = format!("tab {} ({})", self.tab(), clean(&self.scrub(&tab.url), 80));
        let (script, lost) = match self.bring_storage(tab).await {
            Ok(script) => (script, None),
            Err(e) => (None, Some(e)),
        };
        let went = self.navigate(&tab.url).await;
        if let Some(script) = script {
            let session = self.session();
            let _ = session
                .call_within::<serde::de::IgnoredAny>(
                    ANSWER,
                    "Page.removeScriptToEvaluateOnNewDocument",
                    json!({"identifier": script}),
                )
                .await;
        }
        match went {
            // The address stays in the tab: loading it again is all it takes.
            Err(e) => return Some(format!("{shown} did not load again: {e}")),
            Ok(Some(remark)) => return Some(format!("{shown}: {remark}")),
            Ok(None) => {}
        }
        if tab.scroll_x != 0.0 || tab.scroll_y != 0.0 {
            let (x, y) = (tab.scroll_x, tab.scroll_y);
            // The page may still grow to where it was.
            let scroll = format!(
                "(async () => {{
                  for (let i = 0; i < 10; i++) {{
                    scrollTo({{ left: {x}, top: {y}, behavior: 'instant' }})
                    if (Math.abs(scrollX - {x}) + Math.abs(scrollY - {y}) < 2) break
                    await new Promise((r) => setTimeout(r, 100))
                  }}
                }})()"
            );
            let world = self.world("restore");
            let scrolled = world.eval::<Value>(self.session(), "", &scroll);
            let _ = tokio::time::timeout(ANSWER, scrolled).await;
        }
        if let Some(e) = lost {
            return Some(format!("{shown} came back without its sessionStorage: {e}"));
        }
        (tab.unkept > 0).then(|| {
            format!(
                "{shown}: {} values of its sessionStorage were not kept: too large, or with a stored secret in them",
                tab.unkept
            )
        })
    }

    async fn bring_storage(&self, tab: &SavedTab) -> cdp::Result<Option<String>> {
        if tab.origin.is_empty() || tab.storage.is_empty() {
            return Ok(None);
        }
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default();
        let source = storage_script(tab, now + NAVIGATE + LATE);
        let added: Value = self
            .session()
            .call_within(
                ANSWER,
                "Page.addScriptToEvaluateOnNewDocument",
                json!({"source": source, "worldName": "durablebrowsers"}),
            )
            .await?;
        Ok(added["identifier"].as_str().map(str::to_string))
    }
}

/// Writes the storage as the page begins to load. Should it not be taken away again, it writes no more once
/// `until` is over, so that no later load gets old values.
fn storage_script(tab: &SavedTab, until: Duration) -> String {
    format!(
        "((origin, items, until) => {{
          if (Date.now() > until || window !== window.top || location.origin !== origin) return
          try {{ for (const [k, v] of items) sessionStorage.setItem(k, v) }} catch {{}}
        }})({}, {}, {})",
        json!(tab.origin),
        json!(tab.storage),
        until.as_millis()
    )
}

/// The values that fit, the smallest first, in their order, and how many do not.
pub(crate) fn fitting(items: Vec<(String, String)>, most: usize) -> (Vec<(String, String)>, usize) {
    let size = |(key, value): &(String, String)| key.len() + value.len();
    let mut order: Vec<usize> = (0..items.len()).collect();
    order.sort_by_key(|at| size(&items[*at]));
    let mut total = 0;
    let mut keep = vec![false; items.len()];
    for at in order {
        total += size(&items[at]);
        if total > most {
            break;
        }
        keep[at] = true;
    }
    let unkept = keep.iter().filter(|keep| !**keep).count();
    let kept = items
        .into_iter()
        .zip(keep)
        .filter_map(|(item, keep)| keep.then_some(item))
        .collect();
    (kept, unkept)
}

/// The number of a tab's id, `None` for what is none.
fn number(id: &str) -> Option<u32> {
    let digits = id.strip_prefix('t')?;
    let number = digits.parse().ok()?;
    (digits.len() <= 4 && number > 0 && format!("t{number}") == id).then_some(number)
}

impl Tabs {
    /// Dismisses every open dialog: a page stopped in one cannot be read any more.
    pub async fn release_dialogs(&self) {
        let pages = self.pages();
        futures::future::join_all(pages.iter().map(Page::release_dialog)).await;
    }

    /// Reads what the tabs are to come back to. Of a tab that does not answer, or is stopped in a dialog,
    /// what was `known` stays; one that shows nothing is left out.
    pub async fn save(&self, known: &Saved) -> Saved {
        let pages = self.pages();
        let selected = self.selected();
        let read = pages.iter().map(async |page| {
            let is_it = page.same(&selected);
            let id = page.tab();
            let known = known.tabs.iter().find(|tab| tab.id == id);
            (is_it, page.save(known).await)
        });
        let mut saved = Saved::default();
        for (is_it, tab) in futures::future::join_all(read).await {
            let Some(tab) = tab.filter(|tab| is_it || !tab.is_blank()) else {
                continue;
            };
            if is_it {
                saved.selected = saved.tabs.len();
            }
            saved.tabs.push(tab);
        }
        saved
    }

    /// Loads saved tabs into those of a session that just started: the selected one into its tab, each other
    /// into one of its own, in their order and with their ids. The answers are remarks on what is not as it
    /// was.
    pub async fn restore(&self, saved: &Saved) -> Vec<String> {
        let mut remarks = Vec::new();
        let Some(chosen) = saved.tabs.get(saved.selected).or(saved.tabs.first()) else {
            return remarks;
        };
        let first = self.selected();
        // The ids before anything loads: a pop-up that a page opens gets one beyond them.
        {
            let mut state = self.0.state.lock();
            let last = saved.tabs.iter().filter_map(|t| number(&t.id)).max();
            state.next = state.next.max(last.unwrap_or(0) + 1);
            let taken = state
                .list
                .iter()
                .any(|e| e.id == chosen.id && e.target != first.target());
            if number(&chosen.id).is_some()
                && !taken
                && let Some(at) = state.at(first.target())
            {
                state.list[at].id.clone_from(&chosen.id);
                *first.0.tab.lock() = chosen.id.clone();
            }
        }
        let mut loads = vec![(first.clone(), chosen)];
        let mut before = true;
        for tab in saved.tabs.iter().take(MAX_TABS) {
            if std::ptr::eq(tab, chosen) {
                before = false;
                continue;
            }
            let free = number(&tab.id).is_some()
                && !self.0.state.lock().list.iter().any(|e| e.id == tab.id);
            match self.create(free.then(|| tab.id.clone())).await {
                Ok((_, page)) => {
                    if before {
                        self.put_before(&page, &first);
                    }
                    loads.push((page, tab));
                }
                Err(e) => remarks.push(format!(
                    "a saved tab could not be opened again ({}): {e}",
                    clean(&first.scrub(&tab.url), 80)
                )),
            }
        }
        // Together: a session does not take a minute more for each tab to wake.
        let loads = loads.iter().map(|(page, tab)| page.restore(tab));
        remarks.extend(futures::future::join_all(loads).await.into_iter().flatten());
        remarks
    }

    fn put_before(&self, page: &Page, other: &Page) {
        let mut state = self.0.state.lock();
        if let Some(at) = state.at(page.target()) {
            let entry = state.list.remove(at);
            let to = state.at(other.target()).unwrap_or(at);
            state.list.insert(to, entry);
        }
    }
}

#[cfg(test)]
mod tests;
