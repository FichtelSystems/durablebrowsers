//! Downloads. On disk a file has the browser's guid; the name a page gives it is only text.

use std::ffi::OsStr;
use std::io::{ErrorKind, SeekFrom};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use cdp::Event;
use serde::Deserialize;
use serde_json::json;
use tokio::fs::File;
use tokio::io::{AsyncReadExt, AsyncSeekExt, AsyncWriteExt};
use tokio::sync::watch;

use crate::error::fail;
use crate::tabs::{CHANGE, Tabs};
use crate::upload::file_name;
use crate::{Error, Kind, Result, clean};

/// The most downloads a session keeps, and the most bytes of them.
pub const MAX_DOWNLOADS: usize = 20;
const MAX_BYTES: u64 = if cfg!(test) { 1000 } else { 200 << 20 };
/// The most names that are tried for a file beside others.
const NAMES: usize = 1000;
/// How long a read waits for a download that is still coming.
const COMES: Duration = Duration::from_millis(if cfg!(test) { 50 } else { 5000 });

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum DownloadState {
    Running,
    Done,
    Canceled,
    /// It would have taken the session over its bytes.
    TooBig,
}

impl DownloadState {
    pub fn as_str(self) -> &'static str {
        match self {
            DownloadState::Running => "downloading",
            DownloadState::Done => "done",
            DownloadState::Canceled => "canceled",
            DownloadState::TooBig => "too big",
        }
    }
}

/// A file that a page downloaded.
#[derive(Clone, Debug, PartialEq)]
pub struct Download {
    /// "d1".
    pub id: String,
    /// The page's name for it, made safe as a file's name.
    pub name: String,
    /// The host it came from.
    pub host: String,
    pub size: u64,
    /// What the server announced; 0 when it did not.
    pub total: u64,
    pub state: DownloadState,
}

/// A part of a download.
#[derive(Clone, Debug, PartialEq)]
pub struct Piece {
    pub download: Download,
    pub bytes: Vec<u8>,
    /// Where the next part begins; `None` at the end. Not `offset` and the bytes: what must not be shown is
    /// masked in them.
    pub next: Option<u64>,
}

#[derive(Default)]
pub(crate) struct State {
    folder: Option<PathBuf>,
    list: Vec<Entry>,
    /// How many there were: ids go on counting when old ones are dropped.
    count: usize,
}

struct Entry {
    download: Download,
    guid: String,
    /// True once it came to an end, whichever.
    ended: watch::Sender<bool>,
}

impl State {
    /// The bytes of all, or of those that are still coming.
    fn bytes(&self, coming: bool) -> u64 {
        let counts = |e: &&Entry| !coming || !*e.ended.borrow();
        let counted = self.list.iter().filter(counts);
        counted.map(|e| e.download.size).sum()
    }

    /// Drops the oldest that came to an end, with its file; only one that has bytes when those are too many.
    /// False when there is none.
    fn drop_oldest(&mut self, with_bytes: bool) -> bool {
        let goes = |e: &Entry| *e.ended.borrow() && (!with_bytes || e.download.size > 0);
        let Some(at) = self.list.iter().position(goes) else {
            return false;
        };
        let gone = self.list.remove(at);
        if let Some(folder) = &self.folder {
            let _ = std::fs::remove_file(folder.join(&gone.guid));
        }
        true
    }

    /// Whether an id was that of a download which was dropped.
    fn dropped(&self, id: &str) -> bool {
        let number = id.strip_prefix('d').and_then(|n| n.parse::<usize>().ok());
        number.is_some_and(|n| (1..=self.count).contains(&n))
    }
}

fn off_the_disk(id: &str) -> Error {
    Error::new(
        Kind::NotFound,
        format!("download {id} is gone from the disk: click what starts it again"),
    )
}

/// Makes a file that was not there: `to`, or the next free name beside it.
async fn new_file(to: &Path) -> std::io::Result<(PathBuf, File)> {
    let part = |part: Option<&OsStr>| part.unwrap_or_default().to_string_lossy().into_owned();
    let (stem, ending) = (part(to.file_stem()), part(to.extension()));
    let dot = if ending.is_empty() { "" } else { "." };
    let mut path = to.to_path_buf();
    let mut n = 1;
    loop {
        match File::create_new(&path).await {
            Err(e) if e.kind() == ErrorKind::AlreadyExists && n < NAMES => n += 1,
            made => return made.map(|file| (path, file)),
        }
        path.set_file_name(format!("{stem} ({n}){dot}{ending}"));
    }
}

/// A path is made only of a guid that looks like one.
fn is_guid(guid: &str) -> bool {
    (8..=64).contains(&guid.len()) && guid.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-')
}

/// Where a download came from: the host of its address, "this page" for what the page made itself.
fn host_of(url: &str) -> String {
    let url = url.strip_prefix("blob:").unwrap_or(url);
    if url.starts_with("data:") || url.starts_with("null") {
        return "this page".into();
    }
    let host = url
        .split_once("://")
        .map(|(_, rest)| rest.split(['/', '?', '#']).next().unwrap_or_default())
        .map(|host| host.rsplit('@').next().unwrap_or_default())
        .map(|host| match host.rsplit_once(':') {
            Some((name, port)) if port.bytes().all(|b| b.is_ascii_digit()) => name,
            _ => host,
        });
    match host {
        Some(host) if !host.is_empty() => clean(host, 80),
        _ => "unknown".into(),
    }
}

impl Tabs {
    /// Has the browser put what the tabs download into a folder, which is made, and follows it.
    pub async fn downloads_to(&self, folder: PathBuf) -> Result<()> {
        let made = async {
            tokio::fs::create_dir_all(&folder).await?;
            // The browser takes no path that is not whole.
            std::path::absolute(&folder)
        };
        let folder = match made.await {
            Ok(folder) => folder,
            Err(e) => fail!(Browser, "the folder for downloads could not be made: {e}"),
        };
        self.0.downloads.lock().folder = Some(folder.clone());
        let browser = self.0.conn.browser();
        let weak = Arc::downgrade(&self.0);
        let begins = browser.on_async("Browser.downloadWillBegin", move |e| {
            let tabs = Tabs::of(&weak);
            Box::pin(async move {
                if let Some(tabs) = tabs {
                    tabs.download_begins(&e).await;
                }
            })
        });
        let weak = Arc::downgrade(&self.0);
        let comes = browser.on("Browser.downloadProgress", move |e| {
            if let Some(tabs) = Tabs::of(&weak) {
                tabs.download_comes(&e);
            }
        });
        self.0.subscriptions.lock().extend([begins, comes]);
        let mut params =
            json!({"behavior": "allowAndName", "downloadPath": folder, "eventsEnabled": true});
        if let Some(context) = &self.0.context {
            params["browserContextId"] = context.as_str().into();
        }
        browser.tell("Browser.setDownloadBehavior", params).await?;
        Ok(())
    }

    async fn download_begins(&self, e: &Event) {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Begins {
            #[serde(default)]
            frame_id: String,
            guid: String,
            #[serde(default)]
            url: String,
            #[serde(default)]
            suggested_filename: String,
        }
        let Some(begins) = e.read::<Begins>() else {
            return;
        };
        // The browser tells of every session's when they share it.
        if self.0.context.is_some() && !self.has_frame(&begins.frame_id).await {
            return;
        }
        let line = {
            let mut state = self.0.downloads.lock();
            let room = state.list.len() < MAX_DOWNLOADS || state.drop_oldest(false);
            if !room || !is_guid(&begins.guid) {
                None
            } else {
                state.count += 1;
                let download = Download {
                    id: format!("d{}", state.count),
                    name: file_name(&self.0.book.scrub(&begins.suggested_filename)),
                    host: host_of(&self.0.book.scrub(&begins.url)),
                    size: 0,
                    total: 0,
                    state: DownloadState::Running,
                };
                let line = format!(
                    "a download started: {:?} from {}, browser_downloads {{\"id\":\"{}\"}} reads it",
                    download.name, download.host, download.id
                );
                state.list.push(Entry {
                    download,
                    guid: begins.guid.clone(),
                    ended: watch::Sender::new(false),
                });
                Some(line)
            }
        };
        match line {
            Some(line) => self.notice(&line),
            None => {
                self.cancel_download(begins.guid);
                self.selected().notice_count("downloads refused", |n| {
                    let were = if n == 1 {
                        "download was"
                    } else {
                        "downloads were"
                    };
                    format!("{n} {were} refused: at most {MAX_DOWNLOADS} come at once")
                });
            }
        }
        // Behind the notice: the click that waits for it answers with it.
        self.stir();
    }

    fn cancel_download(&self, guid: String) {
        let tabs = self.clone();
        tokio::spawn(async move {
            let mut params = json!({"guid": guid});
            if let Some(context) = &tabs.0.context {
                params["browserContextId"] = context.as_str().into();
            }
            let browser = tabs.0.conn.browser();
            let _ = browser
                .call_within::<serde::de::IgnoredAny>(CHANGE, "Browser.cancelDownload", params)
                .await;
        });
    }

    fn download_comes(&self, e: &Event) {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Comes {
            guid: String,
            // Numbers of JavaScript: a size may come as 1e9.
            #[serde(default)]
            total_bytes: f64,
            #[serde(default)]
            received_bytes: f64,
            #[serde(default)]
            state: String,
        }
        let Some(comes) = e.read::<Comes>() else {
            return;
        };
        let mut state = self.0.downloads.lock();
        let at = |state: &State| state.list.iter().position(|e| e.guid == comes.guid);
        let Some(entry) = at(&state).map(|at| &mut state.list[at]) else {
            return;
        };
        if *entry.ended.borrow() {
            return;
        }
        if entry.download.state == DownloadState::Running {
            entry.download.size = comes.received_bytes.max(0.0) as u64;
            entry.download.total = comes.total_bytes.max(0.0) as u64;
            if comes.state != "canceled" {
                // What will not fit anyway drops none of the others.
                let too_big = entry.download.total > MAX_BYTES || state.bytes(true) > MAX_BYTES;
                if too_big && let Some(at) = at(&state) {
                    state.list[at].download.state = DownloadState::TooBig;
                }
                while !too_big && state.bytes(false) > MAX_BYTES && state.drop_oldest(true) {}
            }
        }
        let path = state.folder.as_ref().map(|f| f.join(&comes.guid));
        let Some(entry) = at(&state).map(|at| &mut state.list[at]) else {
            return;
        };
        let ends = matches!(comes.state.as_str(), "completed" | "canceled");
        match (comes.state.as_str(), entry.download.state) {
            ("completed", DownloadState::Running) => entry.download.state = DownloadState::Done,
            ("canceled", DownloadState::Running) => entry.download.state = DownloadState::Canceled,
            _ => {}
        }
        if ends && entry.download.state != DownloadState::Done {
            entry.download.size = 0;
            if let Some(path) = path {
                let _ = std::fs::remove_file(path);
            }
        }
        if ends {
            entry.ended.send_replace(true);
        } else if entry.download.state == DownloadState::TooBig {
            self.cancel_download(comes.guid);
        }
    }

    /// The session's downloads, the oldest first.
    pub fn downloads(&self) -> Vec<Download> {
        let state = self.0.downloads.lock();
        state.list.iter().map(|e| e.download.clone()).collect()
    }

    /// A download that is there as a whole, and its file; one that is still coming is waited for a moment.
    async fn whole(&self, id: &str) -> Result<(Download, PathBuf)> {
        let find = || {
            let state = self.0.downloads.lock();
            let entry = state.list.iter().find(|e| e.download.id == id)?;
            let path = state.folder.as_ref()?.join(&entry.guid);
            Some((entry.download.clone(), entry.ended.subscribe(), path))
        };
        let Some((_, mut ended, path)) = find() else {
            if self.0.downloads.lock().dropped(id) {
                fail!(
                    NotFound,
                    "download {id} made room for newer ones, as the oldest do: click what starts it again"
                );
            }
            fail!(
                NotFound,
                "no download {}: browser_downloads lists them",
                clean(id, 20)
            );
        };
        let _ = tokio::time::timeout(COMES, ended.wait_for(|ended| *ended)).await;
        let Some((download, _, _)) = find() else {
            fail!(NotFound, "download {id} is gone");
        };
        match download.state {
            DownloadState::Done => {}
            DownloadState::Running => fail!(
                TimedOut,
                "download {id} is still coming ({} of {} bytes): ask again in a moment",
                download.size,
                download.total
            ),
            DownloadState::Canceled => fail!(
                NotFound,
                "download {id} was canceled: click what starts it again"
            ),
            DownloadState::TooBig => fail!(
                Refused,
                "download {id} was canceled: a session holds at most {} MB of downloads",
                MAX_BYTES >> 20
            ),
        }
        Ok((download, path))
    }

    /// The bytes of a download as they came, refused when they are more than `most`.
    pub(crate) async fn downloaded(&self, id: &str, most: u64) -> Result<Vec<u8>> {
        let (download, path) = self.whole(id).await?;
        if download.size > most {
            fail!(
                Refused,
                "download {id} is larger than {} MB, the most that is read",
                most >> 20
            );
        }
        tokio::fs::read(&path).await.map_err(|_| off_the_disk(id))
    }

    /// Copies a download into a file, and says how many bytes it has. What must not be shown is masked in a
    /// text.
    pub async fn save_download(&self, id: &str, to: &Path) -> Result<u64> {
        let bytes = self.to_save(id).await?;
        if let Err(e) = tokio::fs::write(to, &bytes).await {
            fail!(Refused, "download {id} could not be written: {e}");
        }
        Ok(bytes.len() as u64)
    }

    /// [`save_download`](Tabs::save_download) that writes over nothing: when the file is there it takes the
    /// next free name, like `report (2).pdf`, and says which.
    pub async fn save_download_beside(&self, id: &str, to: &Path) -> Result<(PathBuf, u64)> {
        let bytes = self.to_save(id).await?;
        let write = async {
            let (path, mut file) = new_file(to).await?;
            file.write_all(&bytes).await?;
            file.flush().await?;
            std::io::Result::Ok(path)
        };
        match write.await {
            Ok(path) => Ok((path, bytes.len() as u64)),
            Err(e) => fail!(
                Refused,
                "download {id} could not be written ({e}): give a file of another name as `save`"
            ),
        }
    }

    async fn to_save(&self, id: &str) -> Result<Vec<u8>> {
        let (_, path) = self.whole(id).await?;
        let bytes = tokio::fs::read(&path).await.map_err(|_| off_the_disk(id))?;
        Ok(match std::str::from_utf8(&bytes) {
            Ok(text) => self.0.book.scrub(text).into_bytes(),
            Err(_) => bytes,
        })
    }

    /// Reads up to `most` bytes of a download from `offset`; one that is still coming is waited for a moment.
    pub async fn read_download(&self, id: &str, offset: u64, most: usize) -> Result<Piece> {
        let (mut download, path) = self.whole(id).await?;
        let book = &self.0.book;
        // So much more on both sides that a secret over an end of the piece is seen whole.
        let beside = book.reach();
        let start = offset.saturating_sub(beside as u64);
        let read = async {
            let mut file = tokio::fs::File::open(&path).await?;
            let size = file.metadata().await?.len();
            if offset > size {
                return Ok((size, None));
            }
            file.seek(SeekFrom::Start(start)).await?;
            let mut bytes = Vec::new();
            let wanted = (offset - start) + most as u64 + beside as u64;
            file.take(wanted).read_to_end(&mut bytes).await?;
            std::io::Result::Ok((size, Some(bytes)))
        };
        let (size, bytes) = match read.await {
            Ok(read) => read,
            Err(_) => return Err(off_the_disk(id)),
        };
        download.size = size;
        let Some(bytes) = bytes else {
            fail!(
                Argument,
                "offset {offset} is past the end of download {id} ({size} bytes)"
            );
        };
        let from = ((offset - start) as usize).min(bytes.len());
        let mut to = from.saturating_add(most).min(bytes.len());
        let ends = start + to as u64;
        if ends < size
            && let Err(cut) = std::str::from_utf8(&bytes[from..to])
            && cut.error_len().is_none()
            && cut.valid_up_to() > 0
        {
            // A letter that the end goes through is the next piece's.
            to = from + cut.valid_up_to();
        }
        let next = start + to as u64;
        Ok(Piece {
            download,
            bytes: book.scrub_part(&bytes, from..to),
            next: (next < size).then_some(next),
        })
    }
}

#[cfg(test)]
mod tests;
