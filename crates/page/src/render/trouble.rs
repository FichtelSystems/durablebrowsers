//! What went wrong while files were shown: errors of the page and requests that failed.

use std::collections::HashMap;
use std::sync::Arc;

use cdp::Subscription;
use parking_lot::Mutex;
use serde_json::Value;

use super::Site;
use crate::{Page, Result, bare, clean};

const ERRORS: usize = 3;
const FAILED: usize = 5;
/// The most requests whose address is remembered.
const REQUESTS: usize = 1000;

#[derive(Default)]
struct Seen {
    errors: Vec<String>,
    /// Address and why.
    failed: Vec<(String, String)>,
    urls: HashMap<String, String>,
}

/// Follows a page until it is dropped.
pub(crate) struct Trouble {
    seen: Arc<Mutex<Seen>>,
    _handlers: Vec<Subscription>,
}

impl Trouble {
    pub(crate) async fn follow(page: &Page) -> Result<Trouble> {
        let seen: Arc<Mutex<Seen>> = Arc::default();
        let on = |method: &str, take: fn(&mut Seen, &Value)| {
            let seen = seen.clone();
            page.session().on(method, move |e| {
                if let Some(e) = e.read::<Value>() {
                    take(&mut seen.lock(), &e);
                }
            })
        };
        let handlers = vec![
            on("Runtime.consoleAPICalled", |seen, e| {
                if matches!(e["type"].as_str(), Some("error" | "assert")) {
                    let args = e["args"].as_array().into_iter().flatten();
                    let texts: Vec<String> = args.map(said).collect();
                    seen.error(&texts.join(" "));
                }
            }),
            on("Runtime.exceptionThrown", |seen, e| {
                let thrown = &e["exceptionDetails"];
                let text = thrown["exception"]["description"]
                    .as_str()
                    .or(thrown["text"].as_str())
                    .unwrap_or_default();
                seen.error(text.lines().next().unwrap_or_default());
            }),
            on("Network.requestWillBeSent", |seen, e| {
                if let (Some(id), Some(url)) =
                    (e["requestId"].as_str(), e["request"]["url"].as_str())
                    && seen.urls.len() < REQUESTS
                {
                    seen.urls.insert(id.into(), url.into());
                }
            }),
            on("Network.responseReceived", |seen, e| {
                let status = e["response"]["status"].as_i64().unwrap_or(0);
                if status >= 400 {
                    seen.fail(e, &status.to_string());
                }
            }),
            on("Network.loadingFailed", |seen, e| {
                if e["canceled"] != true {
                    let why = e["errorText"].as_str().filter(|why| !why.is_empty());
                    seen.fail(e, why.unwrap_or("refused by the browser"));
                }
            }),
        ];
        page.session().tell("Runtime.enable", ()).await?;
        page.session().tell("Network.enable", ()).await?;
        Ok(Trouble {
            seen,
            _handlers: handlers,
        })
    }

    /// The first errors and the first requests that failed. Files that were not given come first.
    pub(crate) fn tell(&self, page: &Page, site: &Site) -> (Vec<String>, Vec<String>) {
        let seen = self.seen.lock();
        let line = |text: &str| clean(&page.book().scrub_cut(text), 200);
        let errors = seen.errors.iter().map(|e| line(e)).collect();
        let mut failed: Vec<String> = site
            .missing()
            .iter()
            .map(|path| line(&format!("{path}: 404, not among the files")))
            .collect();
        for (url, why) in &seen.failed {
            if url.contains(site.host()) {
                continue; // among the missing ones, or the icon
            }
            let line = line(&format!("{}: {why}", bare(url)));
            if !failed.contains(&line) {
                failed.push(line);
            }
        }
        let more = failed.len().saturating_sub(FAILED);
        failed.truncate(FAILED);
        if more > 0 {
            failed.push(format!("… {more} more"));
        }
        (errors, failed)
    }
}

impl Seen {
    fn error(&mut self, text: &str) {
        if self.errors.len() < ERRORS {
            self.errors.push(clean(text, 200));
        }
    }

    fn fail(&mut self, e: &Value, why: &str) {
        let url = e["requestId"].as_str().and_then(|id| self.urls.get(id));
        if let Some(url) = url
            && self.failed.len() < REQUESTS
        {
            self.failed.push((url.clone(), why.into()));
        }
    }
}

/// An argument of `console.error` as text.
fn said(arg: &Value) -> String {
    match (&arg["value"], &arg["description"]) {
        (Value::String(text), _) | (Value::Null, Value::String(text)) => text.clone(),
        (Value::Null, _) => arg["type"].as_str().unwrap_or_default().into(),
        (value, _) => value.to_string(),
    }
}
