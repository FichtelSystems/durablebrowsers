#![allow(dead_code)] // Each test file uses a part of it.

use std::path::{Path, PathBuf};

use tempfile::TempDir;

/// A folder for one test, on the volume of the stand-in, so that it can be linked there.
pub(crate) fn folder() -> TempDir {
    tempfile::tempdir_in(env!("CARGO_TARGET_TMPDIR")).expect("a folder")
}

/// The stand-in under the name of what it plays, in a folder of its own. A link, as a copy could not be
/// started on Linux while another test starts something.
pub(crate) fn stand_in(root: &Path, role: &str) -> PathBuf {
    let folder = root.join(format!("program-{role}"));
    std::fs::create_dir_all(&folder).expect("a folder");
    let path = folder.join(format!("{role}{}", std::env::consts::EXE_SUFFIX));
    std::fs::hard_link(env!("CARGO_BIN_EXE_stand-in"), &path).expect("a link");
    path
}
