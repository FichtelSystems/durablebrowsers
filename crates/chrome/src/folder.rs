//! Who has a profile folder. A Chrome that starts while a process still holds the folder runs without its
//! cookies and says nothing, so a start waits until nobody does.

use std::collections::HashMap;
use std::io;
use std::path::{Component, Path, PathBuf};
use std::sync::LazyLock;
use std::time::Duration;

use parking_lot::Mutex;
use tokio::time::Instant;

use crate::sys;

/// A process as the system tells it.
#[derive(Clone, Debug)]
pub(crate) struct Proc {
    pub(crate) pid: u32,
    pub(crate) parent: u32,
    /// In the system's own unit; it tells two processes with one number apart.
    pub(crate) created: u64,
    /// Empty when it may not be read.
    pub(crate) args: Vec<String>,
}

/// A process whose command line names a profile folder.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Holder {
    pub pid: u32,
    pub folder: PathBuf,
    /// "browser", "renderer", "utility/network.mojom.NetworkService", …
    pub kind: String,
    /// It belongs to a browser that [`Browser::start`](crate::Browser::start) started. A Chrome somebody
    /// opened by hand on the folder does not.
    pub ours: bool,
    pub(crate) created: u64,
    /// The browser it belongs to.
    pub(crate) root: u32,
}

/// The processes that name `folder`, which lies inside `data`.
pub fn holders(data: &Path, folder: &Path) -> io::Result<Vec<Holder>> {
    let folder = inside(data, folder)?;
    Ok(naming(&sys::processes()?, |f| key(f) == key(&folder)))
}

/// A file of the folder that Chrome opens alone and that is open somewhere. A process that is ending has
/// no command line to read any more but still has its files. Only Windows opens files alone.
pub fn held_file(folder: &Path) -> io::Result<Option<String>> {
    let folder = absolute(folder)?;
    for file in ["lockfile", "Default/Network/Cookies"] {
        if sys::open_elsewhere(&folder.join(file))? {
            return Ok(Some(file.to_string()));
        }
    }
    Ok(None)
}

/// Ends what is left of our own browsers on `folder`, which lies inside `data`, and says how many
/// processes that were. Never one of a browser that runs here now, never a Chrome opened by hand.
pub fn end_holders(data: &Path, folder: &Path) -> io::Result<usize> {
    let folder = inside(data, folder)?;
    let mut ended = 0;
    let mut failed = None;
    for holder in leftovers(&folder, sys::processes)? {
        // Looked at again right before: its number may be another process by now.
        let same = |args: &[String]| {
            switches(args).is_some_and(|s| key(Path::new(&s.folder)) == key(&folder))
        };
        match sys::end(holder.pid, holder.created, &same) {
            Ok(true) => ended += 1,
            Ok(false) => {}
            Err(e) => failed = Some(e),
        }
    }
    match failed {
        Some(e) if ended == 0 => Err(e),
        _ => Ok(ended),
    }
}

/// Our processes on a folder that belong to no browser that runs here.
fn leftovers(
    folder: &Path,
    processes: impl FnOnce() -> io::Result<Vec<Proc>>,
) -> io::Result<Vec<Holder>> {
    let mut found = naming(&processes()?, |f| key(f) == key(folder));
    // Only now: a browser that starts while the processes are listed is among them.
    let live = LIVE.lock();
    if live.get(&key(folder)) == Some(&0) {
        return Ok(Vec::new());
    }
    found.retain(|h| h.ours && !live.values().any(|pid| *pid == h.root));
    Ok(found)
}

/// Somebody who holds a folder.
pub(crate) struct Busy {
    pub(crate) who: String,
    /// A browser that is in use, no leftover: waiting does not help.
    pub(crate) stays: bool,
}

/// Who holds the folder; `None` when a browser may start on it.
pub(crate) fn busy(folder: &Path) -> io::Result<Option<Busy>> {
    if let Some(busy) = held_by(&sys::processes()?, folder) {
        return Ok(Some(busy));
    }
    Ok(held_file(folder)?.map(|file| Busy {
        who: format!("a process that still has its file {file} open"),
        stays: false,
    }))
}

fn held_by(processes: &[Proc], folder: &Path) -> Option<Busy> {
    let holders = naming(processes, |f| key(f) == key(folder));
    // The browser says more than one of its renderers.
    let first = holders
        .iter()
        .find(|h| h.kind == "browser")
        .or(holders.first())?;
    let live = LIVE.lock().values().any(|pid| *pid == first.root);
    // One that is ending has no command line to read any more, and will be gone soon.
    let ending = (processes.iter()).any(|p| p.pid == first.root && p.args.is_empty());
    let whose = match (first.ours, live) {
        (_, true) => "a browser that is in use",
        (true, _) => "an earlier browser of durablebrowsers",
        (false, _) if ending => "a browser that is ending, or that cannot be read",
        (false, _) => "a Chrome that durablebrowsers did not start",
    };
    Some(Busy {
        who: format!("process {} ({}) of {whose}", first.pid, first.kind),
        stays: live || !(first.ours || ending),
    })
}

/// How long a browser in use is waited for: it may just have been told to quit.
const STAYS: Duration = Duration::from_secs(2);

/// Waits until nobody holds the folder; says who does when `limit` is over.
pub(crate) async fn wait_free(folder: &Path, limit: Duration) -> io::Result<Option<Busy>> {
    let started = Instant::now();
    loop {
        let looked = folder.to_path_buf();
        let who = tokio::task::spawn_blocking(move || busy(&looked))
            .await
            .map_err(io::Error::other)??;
        let Some(busy) = who else { return Ok(None) };
        let limit = if busy.stays { limit.min(STAYS) } else { limit };
        if started.elapsed() >= limit {
            return Ok(Some(busy));
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
}

/// The folders that browsers of this process have, with the browser's process, 0 while it starts.
static LIVE: LazyLock<Mutex<HashMap<Vec<String>, u32>>> = LazyLock::new(Mutex::default);

/// A folder taken for one browser; dropped, it is free for the next.
pub(crate) struct Claim(Vec<String>);

impl Claim {
    pub(crate) fn take(folder: &Path) -> Option<Claim> {
        let key = key(folder);
        let mut live = LIVE.lock();
        if live.contains_key(&key) {
            return None;
        }
        live.insert(key.clone(), 0);
        Some(Claim(key))
    }

    pub(crate) fn belongs_to(&self, pid: u32) {
        LIVE.lock().insert(self.0.clone(), pid);
    }
}

impl Drop for Claim {
    fn drop(&mut self) {
        LIVE.lock().remove(&self.0);
    }
}

/// The path as Chrome gets it: absolute, without `..` and without the `\\?\` that Rust puts before a
/// resolved path on Windows.
pub(crate) fn absolute(path: &Path) -> io::Result<PathBuf> {
    let path = std::path::absolute(path)?;
    let text = path.to_string_lossy();
    let path = match text.strip_prefix(r"\\?\") {
        Some(rest) if rest.as_bytes().get(1) == Some(&b':') => PathBuf::from(rest),
        _ => path,
    };
    let mut clean = PathBuf::new();
    for part in path.components() {
        match part {
            Component::ParentDir => {
                clean.pop();
            }
            Component::CurDir => {}
            part => clean.push(part),
        }
    }
    Ok(clean)
}

/// Two paths to one folder have one key. Windows takes no notice of case.
fn key(path: &Path) -> Vec<String> {
    let parts = path
        .components()
        .map(|part| part.as_os_str().to_string_lossy());
    if cfg!(windows) {
        parts.map(|part| part.to_lowercase()).collect()
    } else {
        parts.map(|part| part.into_owned()).collect()
    }
}

/// The folder made absolute; refused unless it lies below `data`.
pub(crate) fn inside(data: &Path, folder: &Path) -> io::Result<PathBuf> {
    let (data, folder) = (absolute(data)?, absolute(folder)?);
    if is_inside(&data, &folder) {
        return Ok(folder);
    }
    Err(io::Error::new(
        io::ErrorKind::InvalidInput,
        format!("{} is not inside the data folder", folder.display()),
    ))
}

pub(crate) fn is_inside(data: &Path, folder: &Path) -> bool {
    let (data, folder) = (key(data), key(folder));
    folder.len() > data.len() && folder.starts_with(&data)
}

struct Switches {
    folder: String,
    /// The switches of a start by `Browser::start`.
    ours: bool,
}

/// The name of a switch as Chrome reads it.
fn switch_name(arg: &str) -> Option<String> {
    let rest = arg
        .strip_prefix("--")
        .or_else(|| arg.strip_prefix('-'))
        .or_else(|| arg.strip_prefix('/').filter(|_| cfg!(windows)))?;
    let name = rest.split('=').next().filter(|name| !name.is_empty())?;
    Some(if cfg!(windows) {
        name.to_lowercase()
    } else {
        name.to_string()
    })
}

/// Reads a command line as Chrome does; `None` unless it names exactly one profile folder.
fn switches(args: &[String]) -> Option<Switches> {
    let mut folder = None;
    let (mut pipe, mut handles, mut over) = (false, cfg!(not(windows)), false);
    for arg in args.iter().skip(1) {
        // What follows is no switch to Chrome.
        over |= arg == "--";
        match switch_name(arg).as_deref() {
            Some("user-data-dir") => {
                let value = arg.strip_prefix("--user-data-dir=")?;
                if over || folder.is_some() || value.is_empty() {
                    return None;
                }
                folder = Some(value.to_string());
            }
            Some("remote-debugging-pipe") => pipe |= !over,
            Some("remote-debugging-io-pipes") => handles |= !over,
            _ => {}
        }
    }
    Some(Switches {
        folder: folder?,
        ours: pipe && handles,
    })
}

fn value<'a>(args: &'a [String], name: &str) -> Option<&'a str> {
    args.iter()
        .skip(1)
        .take_while(|arg| *arg != "--")
        .find_map(|arg| {
            arg.strip_prefix("--")?
                .strip_prefix(name)?
                .strip_prefix('=')
        })
}

pub(crate) fn kind(args: &[String]) -> String {
    match (value(args, "type"), value(args, "utility-sub-type")) {
        (None, _) => "browser".to_string(),
        (Some(kind), None) => kind.to_string(),
        (Some(kind), Some(sub)) => format!("{kind}/{sub}"),
    }
}

/// The processes that name one folder `wanted` accepts, other than this one.
pub(crate) fn naming(processes: &[Proc], wanted: impl Fn(&Path) -> bool) -> Vec<Holder> {
    let by_pid: HashMap<u32, &Proc> = processes.iter().map(|p| (p.pid, p)).collect();
    let mut found = Vec::new();
    for p in processes {
        if p.pid == std::process::id() || p.pid == 0 {
            continue;
        }
        let Some(s) = switches(&p.args) else { continue };
        let folder = Path::new(&s.folder);
        if !folder.is_absolute() {
            continue;
        }
        let Ok(folder) = absolute(folder) else {
            continue;
        };
        if !wanted(&folder) {
            continue;
        }
        let (root, ours) = browser_of(p, &folder, &by_pid);
        found.push(Holder {
            pid: p.pid,
            folder,
            kind: kind(&p.args),
            ours,
            created: p.created,
            root,
        });
    }
    found
}

/// The browser a process belongs to, and whether that one is ours. A process that lost its browser is a
/// leftover, whoever started it: nobody uses it any more.
fn browser_of(process: &Proc, folder: &Path, by_pid: &HashMap<u32, &Proc>) -> (u32, bool) {
    let mut at = process;
    for _ in 0..32 {
        if value(&at.args, "type").is_none()
            && let Some(s) = switches(&at.args)
            && key(Path::new(&s.folder)) == key(folder)
        {
            return (at.pid, s.ours);
        }
        match by_pid.get(&at.parent) {
            // An older number is the parent's; a younger one was given out again.
            Some(parent) if parent.pid != at.pid && parent.created <= at.created => {
                if parent.args.is_empty() {
                    return (parent.pid, false); // it may be a browser that cannot be read
                }
                at = parent;
            }
            _ => break,
        }
    }
    (process.pid, true)
}

/// The arguments of a process that wrote its title over them: Chrome on Linux joins them by spaces. A word
/// before the first switch belongs to the program's path, a word after a switch with a value to that value.
#[cfg_attr(windows, allow(dead_code))]
pub(crate) fn retitled(line: &str) -> Vec<String> {
    let mut args: Vec<String> = Vec::new();
    for word in line.split(' ') {
        let count = args.len();
        match args.last_mut() {
            Some(last) if word.is_empty() => last.push(' '),
            Some(last)
                if !word.starts_with('-')
                    && (count == 1
                        || last.ends_with(' ')
                        || last.starts_with('-') && last.contains('=')) =>
            {
                last.push(' ');
                last.push_str(word);
            }
            _ => args.push(word.to_string()),
        }
    }
    for arg in &mut args {
        if arg.ends_with(' ') {
            arg.pop();
        }
    }
    args
}

#[cfg(test)]
mod tests;
