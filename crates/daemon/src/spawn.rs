//! Starting the daemon so that it outlives whoever asked for it.

use std::io;
use std::path::Path;
use std::process::{Command, Stdio};

/// Has the daemon started by a helper that ends at once. A client that is ended together with everything
/// it started then does not find the daemon among it.
pub(crate) fn through_helper(data: &Path) -> io::Result<()> {
    crate::folder::make(data)?;
    let mut helper = Command::new(std::env::current_exe()?);
    helper
        .args(["start", "--data"])
        .arg(data)
        .current_dir(data)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    detach(&mut helper);
    let status = helper.spawn()?.wait()?;
    if status.success() {
        Ok(())
    } else {
        Err(io::Error::other(format!("durablebrowsers start: {status}")))
    }
}

/// Starts `durablebrowsers serve`, which writes its log into the data folder.
pub(crate) fn serve(data: &Path) -> io::Result<()> {
    crate::folder::make(data)?;
    let log = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(data.join("daemon.log"))?;
    let mut serve = Command::new(std::env::current_exe()?);
    serve
        .args(["serve", "--data"])
        .arg(data)
        // Not the folder of a project, which could then not be deleted.
        .current_dir(data)
        .stdin(Stdio::null())
        .stdout(log.try_clone()?)
        .stderr(log);
    detach(&mut serve);
    serve.spawn().map(drop)
}

/// A child without a console window, which no Ctrl+C of ours reaches.
#[cfg(windows)]
pub(crate) fn detach(command: &mut Command) {
    use std::os::windows::process::CommandExt;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    const CREATE_NEW_PROCESS_GROUP: u32 = 0x200;
    command.creation_flags(CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP);
}

#[cfg(unix)]
pub(crate) fn detach(command: &mut Command) {
    use std::os::unix::process::CommandExt;
    command.process_group(0);
}
