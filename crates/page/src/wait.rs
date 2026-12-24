//! Waiting until something holds, and saying what is there instead when it does not.

use std::time::Duration;

use tokio::time::Instant;

use crate::error::fail;
use crate::{Page, Result, clean};

const PAUSE: Duration = Duration::from_millis(if cfg!(test) { 5 } else { 100 });
/// How long the page may take to say what it shows once the wait is over; taken off the wait's limit.
const TELLS: Duration = Duration::from_millis(if cfg!(test) { 20 } else { 300 });
/// The longest text or address to wait for.
const LONGEST: usize = 200;

/// The one condition of a wait.
#[derive(Clone, Debug, PartialEq)]
pub enum WaitFor {
    /// One of these is on the page.
    Text(Vec<String>),
    /// This is not on the page.
    Gone(String),
    /// The address has this, or is this when it has a `*`, which stands for any run of characters.
    Address(String),
    /// No request is under way and none was for this long.
    Quiet(Duration),
    /// This much time has passed.
    Time(Duration),
}

#[derive(Clone, Debug, PartialEq)]
pub struct Waited {
    pub met: bool,
    pub waited: Duration,
    /// Which of several texts came.
    pub found: Option<String>,
    /// What is there instead, when it was not met: a dialog, requests under way, the page's title.
    pub instead: Option<String>,
}

/// Why a wait ended.
enum End {
    Met(Option<String>),
    /// It cannot be met any more, or its time is up.
    Instead(Option<String>),
}

impl WaitFor {
    fn check(&self) -> Result<()> {
        let texts: Vec<&String> = match self {
            WaitFor::Text(texts) => texts.iter().collect(),
            WaitFor::Gone(text) | WaitFor::Address(text) => vec![text],
            _ => return Ok(()),
        };
        if texts.is_empty() || texts.iter().any(|t| t.trim().is_empty()) {
            fail!(
                Argument,
                "a text or an address to wait for is not empty: give one of text, gone, address, quiet, time"
            );
        }
        if texts.iter().any(|t| t.chars().count() > LONGEST) || texts.len() > 10 {
            fail!(
                Argument,
                "a text or an address to wait for is at most {LONGEST} characters, and at most 10 are given"
            );
        }
        Ok(())
    }
}

impl Page {
    /// Waits for `what`, at most `limit`. Ends early when a dialog opens, which stops the page.
    pub async fn wait(&self, what: &WaitFor, limit: Duration) -> Result<Waited> {
        what.check()?;
        let began = Instant::now();
        let end = began + limit;
        // What the page shows instead is asked within the limit too.
        let until = match what {
            WaitFor::Time(_) => end,
            _ => end - TELLS.min(limit / 4),
        };
        let mut last = None;
        let ended = tokio::select! {
            ended = tokio::time::timeout_at(until, self.unless_dialog(self.met(what, began, &mut last))) => ended,
            () = self.gone() => return Err(crate::act::tab_gone()),
        };
        let ended = match ended {
            Ok(Ok(found)) => End::Met(found?),
            Ok(Err(dialog)) => End::Instead(Some(dialog.text)),
            Err(_) => match last {
                // It never could be looked at.
                Some(e) => return Err(e),
                None => End::Instead(self.instead(what, end).await),
            },
        };
        let (met, found, instead) = match ended {
            End::Met(found) => (true, found, None),
            End::Instead(instead) => (false, None, instead),
        };
        Ok(Waited {
            met,
            waited: began.elapsed(),
            found,
            instead,
        })
    }

    /// Returns when it holds. `last` is why the newest look failed.
    async fn met(
        &self,
        what: &WaitFor,
        began: Instant,
        last: &mut Option<crate::Error>,
    ) -> Result<Option<String>> {
        if let WaitFor::Time(time) = what {
            tokio::time::sleep_until(began + *time).await;
            return Ok(None);
        }
        loop {
            let looked = Instant::now();
            match self.holds(what, began).await {
                Ok(Some(found)) => return Ok(found),
                Ok(None) => *last = None,
                Err(e) if e.kind == crate::Kind::Ended => return Err(e),
                // A page on its way to the next one does not answer; the next look may.
                Err(e) => *last = Some(e),
            }
            // A page that is slow to read is not read all the time.
            tokio::time::sleep(PAUSE.max(looked.elapsed() * 2)).await;
        }
    }

    async fn holds(&self, what: &WaitFor, began: Instant) -> Result<Option<Option<String>>> {
        match what {
            WaitFor::Text(texts) => {
                for text in texts {
                    if self.shows(text).await? {
                        let one = texts.len() == 1;
                        return Ok(Some((!one).then(|| text.clone())));
                    }
                }
                Ok(None)
            }
            WaitFor::Gone(text) => Ok((!self.shows(text).await?).then_some(None)),
            WaitFor::Address(pattern) => {
                let url = self.address_to_match().await?;
                Ok(address_matches(pattern, &url).then_some(None))
            }
            WaitFor::Quiet(time) => {
                let quiet = self.quiet();
                let calm = quiet.for_.min(began.elapsed());
                Ok((quiet.pending == 0 && calm >= *time).then_some(None))
            }
            WaitFor::Time(_) => Ok(None),
        }
    }

    /// The address to compare with what the agent gives.
    pub(crate) async fn address_to_match(&self) -> Result<String> {
        let (url, _) = self.raw_info().await?;
        Ok(self.book().scrub_stored(&url))
    }

    /// What is there instead of what was waited for.
    async fn instead(&self, what: &WaitFor, end: Instant) -> Option<String> {
        let mut said = Vec::new();
        match self.quiet().pending {
            0 if matches!(what, WaitFor::Quiet(_)) => {
                said.push("requests come and go: a shorter quiet, or a text, can be met".into());
            }
            0 => {}
            1 => said.push("1 request is still under way: browser_network lists it".into()),
            n => said.push(format!(
                "{n} requests are still under way: browser_network lists them"
            )),
        }
        if let Ok(Ok(Ok((url, title)))) =
            tokio::time::timeout_at(end, self.unless_dialog(self.info())).await
        {
            let page = match clean(&title, 80) {
                title if title.is_empty() => clean(&url, 120),
                title => format!("{title:?} at {}", clean(&url, 120)),
            };
            let still = if self.now().loading {
                "still loads"
            } else {
                "is shown"
            };
            said.push(format!("{page} {still}"));
        } else {
            said.push("the page does not answer: its script is busy".into());
        }
        (!said.is_empty()).then(|| said.join("; "))
    }
}

/// Whether an address has the pattern in it, or is it when it has a `*`. Case does not count.
pub(crate) fn address_matches(pattern: &str, address: &str) -> bool {
    let (pattern, address) = (pattern.to_lowercase(), address.to_lowercase());
    if !pattern.contains('*') {
        return address.contains(&pattern);
    }
    let mut parts = pattern.split('*');
    let first = parts.next().unwrap_or_default();
    let last = parts.next_back().unwrap_or_default();
    let Some(rest) = address.strip_prefix(first) else {
        return false;
    };
    let Some(mut rest) = rest.strip_suffix(last) else {
        return false;
    };
    for part in parts {
        match rest.find(part) {
            Some(at) => rest = &rest[at + part.len()..],
            None => return false,
        }
    }
    true
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::site;
    use serde_json::json;

    #[test]
    fn an_address_matches_in_part_or_with_stars_as_a_whole() {
        for (pattern, address, want) in [
            ("/cart", "https://shop.test/cart?x=1", true),
            ("/CART", "https://shop.test/cart", true),
            ("/done", "https://shop.test/cart", false),
            ("https://*/cart", "https://shop.test/cart", true),
            ("https://*/cart", "https://shop.test/cart?x=1", false),
            ("*order=*", "https://shop.test/?order=5", true),
            ("*a*b*c", "xxaxxbxxc", true),
            ("*a*b*c", "xxbxxaxxc", false),
            ("ab*ba", "aba", false),
            ("**", "", true),
        ] {
            assert_eq!(
                address_matches(pattern, address),
                want,
                "{pattern} {address}"
            );
        }
    }

    #[tokio::test]
    async fn an_address_is_waited_for() {
        let site = site().await;
        let page = site.page.clone();
        let what = WaitFor::Address("/done".into());
        let waiting = tokio::spawn(async move { page.wait(&what, Duration::from_secs(5)).await });
        tokio::time::sleep(Duration::from_millis(20)).await;
        site.fake.on("Page.getNavigationHistory", |_| {
            json!({"currentIndex": 0, "entries": [{"url": "https://site.example/done", "title": "Done"}]})
        });
        let waited = waiting.await.unwrap().unwrap();
        assert!(waited.met && waited.instead.is_none(), "{waited:?}");
    }

    #[tokio::test]
    async fn a_wait_that_is_over_says_what_is_there_instead() {
        let site = site().await;
        let limit = Duration::from_millis(100);
        let what = WaitFor::Address("/done".into());
        let waited = site.page.wait(&what, limit).await.unwrap();
        assert!(!waited.met && waited.waited <= limit + Duration::from_millis(30));
        let instead = waited.instead.unwrap();
        assert_eq!(instead, r#""A page" at https://site.example/a is shown"#);
    }

    #[tokio::test]
    async fn an_address_is_matched_as_it_is_and_shown_masked() {
        let site = site().await;
        site.page.book().hold("site");
        let limit = Duration::from_millis(100);
        let there = WaitFor::Address("site.example/a".into());
        assert!(site.page.wait(&there, limit).await.unwrap().met);
        let not = WaitFor::Address("/done".into());
        let instead = site.page.wait(&not, limit).await.unwrap().instead.unwrap();
        assert!(!instead.contains("site"), "{instead}");
        // A stored one would be found letter by letter.
        site.page.book().hold_stored("site.example");
        for part in ["site.ex", "https://s", "*//s*"] {
            let there = WaitFor::Address(part.into());
            assert!(!site.page.wait(&there, limit).await.unwrap().met, "{part}");
        }
        let around = WaitFor::Address("https://*/a".into());
        assert!(site.page.wait(&around, limit).await.unwrap().met);
    }

    #[tokio::test]
    async fn a_page_that_hangs_costs_no_more_than_the_limit() {
        let site = site().await;
        site.fake
            .on("Page.getNavigationHistory", |_| cdp::fake::Reply::Nothing);
        let limit = Duration::from_millis(100);
        let what = WaitFor::Address("/done".into());
        let waited = site.page.wait(&what, limit).await.unwrap();
        assert!(waited.waited < limit * 2, "{waited:?}");
        assert!(waited.instead.unwrap().contains("does not answer"));
    }

    #[tokio::test]
    async fn a_dialog_ends_a_wait() {
        let site = site().await;
        let page = site.page.clone();
        let what = WaitFor::Time(Duration::from_secs(10));
        let waiting = tokio::spawn(async move { page.wait(&what, Duration::from_secs(10)).await });
        tokio::time::sleep(Duration::from_millis(10)).await;
        site.emit(
            "Page.javascriptDialogOpening",
            json!({"message": "Sure?", "type": "confirm"}),
        );
        let waited = waiting.await.unwrap().unwrap();
        assert!(!waited.met && waited.waited < Duration::from_secs(5));
        assert!(waited.instead.unwrap().contains("browser_dialog"));
    }

    #[tokio::test]
    async fn what_can_never_be_met_is_refused() {
        let site = site().await;
        for what in [
            WaitFor::Text(vec![]),
            WaitFor::Text(vec![" ".into()]),
            WaitFor::Gone(String::new()),
            WaitFor::Address("x".repeat(201)),
        ] {
            let e = site.page.wait(&what, PAUSE).await.unwrap_err();
            assert_eq!(e.kind, crate::Kind::Argument, "{what:?}");
        }
        // No request was seen: quiet since long, but only from now on.
        let what = WaitFor::Quiet(Duration::from_millis(20));
        let waited = site.page.wait(&what, Duration::from_secs(1)).await.unwrap();
        assert!(waited.met && waited.waited >= Duration::from_millis(20));
    }
}
