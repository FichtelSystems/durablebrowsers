//! What our browsers cost.

use std::io;
use std::path::{Path, PathBuf};
use std::time::Duration;

use crate::{folder, sys};

#[derive(Clone, Debug)]
pub struct Process {
    pub pid: u32,
    /// The profile folder of its browser.
    pub folder: PathBuf,
    /// "browser", "renderer", "gpu-process", "utility/network.mojom.NetworkService", …
    pub kind: String,
    /// The memory it shares with no other process, in bytes.
    pub private: u64,
    /// The processor time it used so far.
    pub cpu: Duration,
}

/// Every process of our browsers whose folder lies inside `data`.
pub fn list(data: &Path) -> io::Result<Vec<Process>> {
    let data = folder::absolute(data)?;
    let mut holders = folder::naming(&sys::processes()?, |f| folder::is_inside(&data, f));
    holders.retain(|h| h.ours);
    // One that ended meanwhile is none.
    Ok(holders
        .into_iter()
        .filter_map(|h| {
            let (private, cpu) = sys::usage(h.pid, h.created)?;
            Some(Process {
                pid: h.pid,
                folder: h.folder,
                kind: h.kind,
                private,
                cpu,
            })
        })
        .collect())
}

/// The computer's memory in bytes, 0 when it does not say.
pub fn total_memory() -> u64 {
    sys::total_memory()
}
