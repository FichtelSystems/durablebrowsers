//! Files for a page: a file input, or the chooser a click opened.

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use cdp::Session;
use serde::Deserialize;
use serde_json::json;
use tokio::sync::Notify;

use crate::act::{Act, script};
use crate::error::fail;
use crate::forms::MAX_ITEMS;
use crate::pointer::ClickOptions;
use crate::world::Arg;
use crate::{Kind, Page, Result};

const INPUT: &str = script!("file_input.js");

/// The most bytes of files one page keeps for its inputs.
const MAX_KEPT: u64 = 100 << 20;
/// The most bytes of a file's name: systems take 255, and others may put something before or behind it.
const NAME: usize = 200;
/// The longest extension that a cut name keeps.
const EXTENSION: usize = 20;
/// How long an upload waits for the chooser that a click just opened.
const OPENS: Duration = Duration::from_millis(if cfg!(test) { 30 } else { 2000 });

/// A file to upload.
#[derive(Clone, Debug, PartialEq)]
pub struct File {
    pub name: String,
    pub bytes: Vec<u8>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Uploaded {
    /// The element that got them; for the chooser "the file chooser".
    pub what: String,
    /// Their names as the page sees them.
    pub names: Vec<String>,
}

#[derive(Default)]
pub(crate) struct State {
    chooser: Option<Chooser>,
    opened: Arc<Notify>,
    /// An upload opens the next chooser itself and answers it: nobody has to be told.
    answers: bool,
    kept: Vec<Kept>,
    /// Counts the documents: files of an earlier one may go.
    document: u64,
}

/// A chooser that a click opened and nobody answered yet.
#[derive(Clone)]
struct Chooser {
    several: bool,
    node: Option<i64>,
    session: Session,
}

struct Kept {
    folder: PathBuf,
    bytes: u64,
    document: u64,
}

/// While it lives, choosers are answered by the upload that opened them.
struct Answers(Page);

impl Answers {
    fn begin(page: &Page) -> Answers {
        let mut state = page.parts().upload.lock();
        (state.chooser, state.answers) = (None, true);
        Answers(page.clone())
    }
}

impl Drop for Answers {
    fn drop(&mut self) {
        self.0.parts().upload.lock().answers = false;
    }
}

/// Registers handlers, before anything is enabled.
pub(crate) fn listen(page: &Page) {
    listen_on(page, page.session());
}

fn listen_on(page: &Page, session: &Session) {
    let (weak, on) = (page.weak(), session.id().to_string());
    session
        .on("Page.fileChooserOpened", move |e| {
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Opened {
                #[serde(default)]
                mode: String,
                backend_node_id: Option<i64>,
            }
            let (Some(page), Some(opened)) = (weak.get(), e.read::<Opened>()) else {
                return;
            };
            let several = opened.mode == "selectMultiple";
            {
                let mut state = page.parts().upload.lock();
                state.chooser = Some(Chooser {
                    several,
                    node: opened.backend_node_id,
                    session: page.conn().session(&on),
                });
                state.opened.notify_waiters();
                if state.answers {
                    return;
                }
            }
            let takes = if several { "several files" } else { "one file" };
            page.notice(&format!(
                "a file chooser opened ({takes}): browser_upload without a ref answers it"
            ));
        })
        .keep();
}

/// Asks the browser for what the handlers need.
pub(crate) async fn enable(page: &Page) -> Result<()> {
    intercept(page.session()).await
}

/// A frame of another process can be reached: its choosers are its own.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    listen_on(page, session);
    intercept(session).await
}

async fn intercept(session: &Session) -> Result<()> {
    session
        .tell(
            "Page.setInterceptFileChooserDialog",
            json!({"enabled": true}),
        )
        .await?;
    Ok(())
}

/// The main frame shows another document.
pub(crate) fn new_document(page: &Page, _url: &str) {
    let mut state = page.parts().upload.lock();
    state.chooser = None;
    state.document += 1;
}

/// The tab is let go: no page reads its files any more.
pub(crate) fn detached(page: &Page) {
    let kept = std::mem::take(&mut page.parts().upload.lock().kept);
    for kept in kept {
        let _ = std::fs::remove_dir_all(kept.folder);
    }
}

impl Page {
    /// Whether a file chooser is open.
    pub fn chooser(&self) -> bool {
        self.parts().upload.lock().chooser.is_some()
    }

    /// Gives files to a file input, to the one an element names, holds or opens, or without a ref to the
    /// chooser that is open.
    pub async fn upload(&self, r: Option<&str>, files: Vec<File>) -> Result<Uploaded> {
        if files.is_empty() {
            fail!(Argument, "no files: give paths or files");
        }
        if files.len() > MAX_ITEMS {
            fail!(Argument, "at most {MAX_ITEMS} files go in one call");
        }
        let mut act = Act::begin(self, "browser_upload").await?;
        let Some(r) = r else {
            let names = act.answer_chooser(&files, OPENS).await?;
            return Ok(Uploaded {
                what: "the file chooser".into(),
                names,
            });
        };
        let element = self.element(r)?;
        let what = format!("{r} ({})", element.what);
        let find = async {
            let on = act.world.element(r, &element).await?;
            let count = [Arg::from(files.len())];
            match act.world.call_object(&on, INPUT, &count).await? {
                Some(input) => Ok(Ok(input)),
                None => {
                    let why: String = act.world.call(&on, INPUT, &count).await?;
                    Ok(Err(why))
                }
            }
        };
        match act.timely(find).await? {
            Ok(input) => {
                act.aim_at(r).await;
                let paths = self.keep_all(&files).await?;
                let to = json!({"objectId": input.id});
                let names = act.give(&input.session.0, to, &paths).await;
                let names = names.map_err(|e| crate::world::gone(r, &element, e))?;
                return Ok(Uploaded {
                    what: element.what,
                    names,
                });
            }
            Err(why) => match why.as_str() {
                "disabled" => fail!(
                    Disabled,
                    "the file input of {what} is disabled: do first what the page asks for before it"
                ),
                "single" => fail!(Argument, "the file input of {what} takes one file"),
                "several" => fail!(
                    Argument,
                    "{what} holds several file inputs: give the ref of one from browser_snapshot"
                ),
                _ => {}
            },
        }
        // A button that makes its input only when it is clicked.
        let answers = Answers::begin(self);
        let acted = act.click(r, &ClickOptions::default()).await?;
        let answered = act.answer_chooser(&files, OPENS).await;
        drop(answers);
        match answered {
            Ok(names) => Ok(Uploaded {
                what: acted.what,
                names,
            }),
            Err(e) if e.kind == Kind::NotFound => fail!(
                NotFound,
                "{what} is no file input, holds none, and opened no file chooser when it was clicked: take a new snapshot to find what does"
            ),
            Err(e) => Err(e),
        }
    }
}

impl Act {
    async fn answer_chooser(&self, files: &[File], wait: Duration) -> Result<Vec<String>> {
        let opened = self.page.parts().upload.lock().opened.clone();
        let told = opened.notified();
        tokio::pin!(told);
        told.as_mut().enable();
        if !self.page.chooser() {
            let _ = tokio::time::timeout(wait, told).await;
        }
        let chooser = self.page.parts().upload.lock().chooser.clone();
        let Some(chooser) = chooser else {
            fail!(
                NotFound,
                "no file chooser is open: click what opens one first, or give the ref of a file input"
            );
        };
        if files.len() > 1 && !chooser.several {
            fail!(Argument, "the file chooser takes one file");
        }
        let Some(node) = chooser.node else {
            fail!(
                NotFound,
                "this file chooser has no input to give files to: look for a file input with browser_find"
            );
        };
        // Before the chooser is used up: files that cannot be kept leave it open.
        let paths = self.page.keep_all(files).await?;
        let to = json!({"backendNodeId": node});
        let names = self.give(&chooser.session, to, &paths).await;
        self.page.parts().upload.lock().chooser = None;
        names.map_err(|e| match e.kind {
            Kind::Browser => crate::Error::new(
                Kind::StaleRef,
                "the file chooser's input is gone from the page: click what opens it again",
            ),
            _ => e,
        })
    }

    /// Hands files that are on the disk to an input. An error of the browser means the input.
    async fn give(
        &self,
        session: &Session,
        mut to: serde_json::Value,
        paths: &[PathBuf],
    ) -> Result<Vec<String>> {
        to["files"] = json!(paths);
        self.timely(async { Ok(session.tell("DOM.setFileInputFiles", to).await?) })
            .await?;
        Ok(paths
            .iter()
            .filter_map(|p| p.file_name())
            .map(|n| n.to_string_lossy().into_owned())
            .collect())
    }
}

impl Page {
    async fn keep_all(&self, files: &[File]) -> Result<Vec<PathBuf>> {
        let mut paths = Vec::new();
        for file in files {
            paths.push(self.keep(file).await?);
        }
        Ok(paths)
    }

    /// Writes a file into a folder of its own, so that two of one name are both kept: the page reads it only
    /// when its form is sent.
    async fn keep(&self, file: &File) -> Result<PathBuf> {
        static NEXT: AtomicU64 = AtomicU64::new(1);
        let Some(folder) = self.tabs().and_then(|tabs| tabs.uploads()) else {
            fail!(
                Browser,
                "this session has no folder for uploads: open a new one with browser_open"
            );
        };
        let bytes = file.bytes.len() as u64;
        let mut old = Vec::new();
        {
            let mut state = self.parts().upload.lock();
            let document = state.document;
            let kept = |state: &State| state.kept.iter().map(|k| k.bytes).sum::<u64>();
            // The files of pages that are gone make room.
            while kept(&state) + bytes > MAX_KEPT {
                match state.kept.iter().position(|k| k.document < document) {
                    Some(at) => old.push(state.kept.remove(at).folder),
                    None => fail!(
                        Refused,
                        "this page holds at most {} MB of uploaded files: send its form or load it again first",
                        MAX_KEPT >> 20
                    ),
                }
            }
        }
        for folder in old {
            let _ = tokio::fs::remove_dir_all(folder).await;
        }
        let number = NEXT.fetch_add(1, Ordering::Relaxed);
        let own = folder.join(format!("{}-{number}", std::process::id()));
        let path = own.join(file_name(&file.name));
        let written = async {
            tokio::fs::create_dir_all(&own).await?;
            tokio::fs::write(&path, &file.bytes).await?;
            // The browser takes no path that is not whole.
            std::path::absolute(&path)
        };
        match written.await {
            Ok(path) => {
                {
                    let mut state = self.parts().upload.lock();
                    let document = state.document;
                    state.kept.push(Kept {
                        folder: own,
                        bytes,
                        document,
                    });
                }
                // It closed meanwhile, and took only the files from before.
                if self.is_gone() {
                    detached(self);
                    return Err(crate::act::tab_gone());
                }
                Ok(path)
            }
            Err(e) => {
                tracing::warn!(error = %e, "a file for a page could not be written");
                let _ = tokio::fs::remove_dir_all(own).await;
                fail!(
                    Browser,
                    "the file could not be written to the disk for the page ({e}): nothing was uploaded"
                )
            }
        }
    }
}

/// A name that a folder takes on every system, made of one that a caller or a page gave: its last part,
/// without what paths are made of, at most 200 bytes with its extension, and never a device's.
pub fn file_name(name: &str) -> String {
    let last = name
        .trim_end_matches(['/', '\\'])
        .rsplit(['/', '\\'])
        .next()
        .unwrap_or_default();
    let plain: String = last
        .chars()
        .map(|c| match c {
            '/' | '\\' | ':' | '*' | '?' | '"' | '<' | '>' | '|' => '_',
            c if c.is_control() => '_',
            c => c,
        })
        .collect();
    let name = shortened(plain.trim_matches([' ', '.']));
    let name = name.as_str();
    if name.is_empty() || name == "_" {
        return "file".into();
    }
    if is_device(name) || Path::new(name).components().count() != 1 {
        return format!("_{name}");
    }
    name.to_string()
}

/// At most [`NAME`] bytes of a name, its extension among them.
fn shortened(name: &str) -> String {
    if name.len() <= NAME {
        return name.to_string();
    }
    let extension = name.rfind('.').map(|at| &name[at..]);
    let extension = extension.filter(|e| e.len() <= EXTENSION).unwrap_or("");
    let end = name.floor_char_boundary(NAME - extension.len());
    format!("{}{extension}", name[..end].trim_end_matches([' ', '.']))
}

/// Windows opens a device for these, with any extension.
fn is_device(name: &str) -> bool {
    let stem = name.split('.').next().unwrap_or_default();
    let stem = stem.trim_end().to_lowercase();
    if matches!(
        stem.as_str(),
        "con" | "prn" | "aux" | "nul" | "conin$" | "conout$"
    ) {
        return true;
    }
    let port = stem.strip_prefix("com").or(stem.strip_prefix("lpt"));
    port.is_some_and(|n| {
        let mut chars = n.chars();
        matches!(
            (chars.next(), chars.next()),
            (Some('0'..='9' | '¹' | '²' | '³'), None)
        )
    })
}

#[cfg(test)]
mod tests;
