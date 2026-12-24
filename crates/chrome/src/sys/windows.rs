mod processes;
mod start;

pub(crate) use processes::*;
pub(crate) use start::*;

use std::io;
use std::os::windows::ffi::OsStrExt;
use std::os::windows::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};

use windows_sys::Win32::Foundation::{
    ERROR_ACCESS_DENIED, ERROR_FILE_NOT_FOUND, ERROR_LOCK_VIOLATION, ERROR_PATH_NOT_FOUND,
    ERROR_SHARING_VIOLATION,
};

/// A path or text as Windows takes it.
fn wide(text: impl AsRef<std::ffi::OsStr>) -> Vec<u16> {
    text.as_ref().encode_wide().chain([0]).collect()
}

/// The error of the last call, unless it returned something.
fn checked(result: i32) -> io::Result<()> {
    if result == 0 {
        Err(io::Error::last_os_error())
    } else {
        Ok(())
    }
}

/// Where a browser may be, best first.
pub(crate) fn places() -> Vec<PathBuf> {
    let root = |name: &str| std::env::var_os(name).map(PathBuf::from);
    let program = |root: PathBuf, vendor: &str| root.join(vendor).join(r"Application\chrome.exe");
    let mut places: Vec<PathBuf> = ["ProgramFiles", "ProgramFiles(x86)", "LocalAppData"]
        .into_iter()
        .filter_map(root)
        .map(|root| program(root, r"Google\Chrome"))
        .collect();
    places.extend(root("LocalAppData").map(|root| program(root, "Chromium")));
    let path = std::env::var_os("PATH").unwrap_or_default();
    for name in ["chrome.exe", "chromium.exe"] {
        places.extend(std::env::split_paths(&path).map(|folder| folder.join(name)));
    }
    places
}

/// Whether the file is open in a process that lets nobody else open it.
pub(crate) fn open_elsewhere(file: &Path) -> io::Result<bool> {
    let opened = std::fs::File::options().read(true).share_mode(0).open(file);
    let Err(e) = opened else { return Ok(false) };
    match e.raw_os_error().unwrap_or_default() as u32 {
        ERROR_FILE_NOT_FOUND | ERROR_PATH_NOT_FOUND => Ok(false),
        ERROR_SHARING_VIOLATION | ERROR_LOCK_VIOLATION | ERROR_ACCESS_DENIED => Ok(true),
        _ => Err(e),
    }
}

/// The lock of a folder is an open file here, which goes with its process.
pub(crate) fn unlock(_folder: &Path) -> bool {
    false
}
