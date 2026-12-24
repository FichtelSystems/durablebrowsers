//! A page's own dialogs (`alert`, `confirm`, `prompt`, "leave this page?"). While one is open the page
//! answers nothing, so nothing may wait for it: whatever runs ends at once and the agent is told.

use std::future::Future;
use std::time::Duration;

use serde::Deserialize;
use serde_json::json;
use tokio::sync::watch;

use crate::error::fail;
use crate::{Error, Kind, Page, Result, clean};

/// How long a dialog that nobody answers stays: then it is dismissed, so that a page is never lost to one.
const UNANSWERED: Duration = Duration::from_secs(60);
/// How long an answer waits for a tab that opened with its dialog to be set up.
const SET_UP: Duration = Duration::from_secs(5);

/// An open dialog.
#[derive(Clone, Debug, PartialEq)]
pub struct Dialog {
    /// `alert`, `confirm`, `prompt` or `beforeunload`.
    pub kind: String,
    pub message: String,
    /// What a prompt holds already.
    pub preset: String,
    number: u64,
}

impl Dialog {
    /// One line for an answer.
    pub fn line(&self) -> String {
        let what = match self.kind.as_str() {
            "beforeunload" => "the page asks whether to leave it".to_string(),
            kind => format!("a dialog is open: {kind} {:?}", self.message),
        };
        format!("{what}: answer it with browser_dialog")
    }
}

#[derive(Default)]
pub(crate) struct State {
    open: watch::Sender<Option<Dialog>>,
}

pub(crate) fn listen(page: &Page) {
    let weak = page.weak();
    page.session()
        .on("Page.javascriptDialogOpening", move |e| {
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Opening {
                message: String,
                r#type: String,
                #[serde(default)]
                default_prompt: String,
            }
            let (Some(page), Some(opening)) = (weak.get(), e.read::<Opening>()) else {
                return;
            };
            let number = page
                .0
                .dialogs
                .open
                .borrow()
                .as_ref()
                .map_or(0, |d| d.number)
                + 1;
            let number = number.max(page.starts() << 16);
            let kind = match opening.r#type.as_str() {
                known @ ("alert" | "confirm" | "prompt" | "beforeunload") => known,
                _ => "alert",
            };
            page.0.dialogs.open.send_replace(Some(Dialog {
                kind: kind.to_string(),
                message: clean(&page.scrub(&opening.message), 200),
                preset: clean(&page.scrub(&opening.default_prompt), 200),
                number,
            }));
            tokio::spawn(async move {
                tokio::time::sleep(UNANSWERED).await;
                let still = page
                    .dialog()
                    .filter(|d| d.number == number && !page.is_gone());
                if let Some(dialog) = still {
                    page.release_dialog().await;
                    page.notice(&format!(
                        "nobody answered the {} {:?}, so it was dismissed",
                        dialog.kind, dialog.message
                    ));
                }
            });
        })
        .keep();
    let weak = page.weak();
    page.session()
        .on("Page.javascriptDialogClosed", move |_| {
            if let Some(page) = weak.get() {
                page.0.dialogs.open.send_replace(None);
            }
        })
        .keep();
}

impl Page {
    /// The dialog that is open.
    pub fn dialog(&self) -> Option<Dialog> {
        self.0.dialogs.open.borrow().clone()
    }

    /// Runs `work` and gives it up when a dialog opens or is open: the page would not answer.
    pub(crate) async fn unless_dialog<T>(&self, work: impl Future<Output = T>) -> Result<T> {
        let mut open = self.0.dialogs.open.subscribe();
        tokio::select! {
            biased;
            done = work => Ok(done),
            dialog = async { open.wait_for(Option::is_some).await.ok().and_then(|d| d.clone()) } => {
                let line = dialog.map_or_else(|| "a dialog opened".into(), |d| d.line());
                Err(Error::new(Kind::Dialog, line))
            }
        }
    }

    /// Refuses at once while a dialog is open.
    pub(crate) fn no_dialog(&self) -> Result<()> {
        match self.dialog() {
            Some(dialog) => Err(Error::new(Kind::Dialog, dialog.line())),
            None => Ok(()),
        }
    }

    /// Answers the open dialog and says which one it was.
    pub async fn answer_dialog(&self, accept: bool, text: Option<&str>) -> Result<Dialog> {
        let Some(dialog) = self.dialog() else {
            fail!(NotFound, "no dialog is open");
        };
        if text.is_some() && dialog.kind != "prompt" {
            fail!(
                Argument,
                "only a prompt takes a text; this is {}",
                dialog.kind
            );
        }
        let mut answer = json!({"accept": accept});
        if let Some(text) = text {
            answer["promptText"] = text.into();
        }
        self.session()
            .tell("Page.handleJavaScriptDialog", answer)
            .await?;
        // The event that says so may come later than the answer.
        self.0.dialogs.open.send_if_modified(|open| {
            let same = open.as_ref().is_some_and(|d| d.number == dialog.number);
            if same {
                *open = None;
            }
            same
        });
        // A tab that opened with it is only set up now.
        let whole = tokio::time::timeout(SET_UP, self.whole());
        let _ = self.unless_dialog(whole).await;
        Ok(dialog)
    }

    /// Returns when no dialog is open.
    pub(crate) async fn dialog_closed(&self) {
        let mut open = self.0.dialogs.open.subscribe();
        let _ = open.wait_for(Option::is_none).await;
    }

    /// Dismisses an open dialog, for what the daemon does itself: a close or a sleep never waits for one.
    pub async fn release_dialog(&self) {
        if self.dialog().is_some() {
            let _ = tokio::time::timeout(
                Duration::from_secs(2),
                self.session()
                    .tell("Page.handleJavaScriptDialog", json!({"accept": false})),
            )
            .await;
            self.0.dialogs.open.send_replace(None);
        }
    }
}
