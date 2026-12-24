//! Programs this one starts: without a console window, and out of the reach of whatever may end this one.

use std::ffi::OsStr;
use std::io::{self, Read};
use std::path::Path;
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, Instant};

/// How much of what a program says is kept.
const SAID: usize = 64 * 1024;

/// Runs a program to its end: what it printed, or why it failed in its own words. It may start others that
/// live on, so nobody waits for its output to be closed.
pub(crate) fn run(
    program: &Path,
    args: &[impl AsRef<OsStr>],
    limit: Duration,
) -> Result<String, String> {
    let name = program.file_name().unwrap_or(program.as_os_str());
    let name = name.to_string_lossy();
    let mut command = Command::new(program);
    command
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let mut child = outlive(&mut command).map_err(|e| format!("{name} did not start: {e}"))?;
    let (out, err) = (Said::default(), Said::default());
    let readers = [
        child.stdout.take().map(|pipe| out.read(pipe)),
        child.stderr.take().map(|pipe| err.read(pipe)),
    ];
    let deadline = Instant::now() + limit;
    let status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(25)),
            Ok(None) => {
                let _ = child.kill();
                let _ = child.wait();
                let secs = limit.as_secs();
                return Err(format!("{name} was not done after {secs} s"));
            }
            Err(e) => return Err(format!("{name}: {e}")),
        }
    };
    let grace = Instant::now() + Duration::from_millis(300);
    while Instant::now() < grace && readers.iter().flatten().any(|r| !r.is_finished()) {
        std::thread::sleep(Duration::from_millis(5));
    }
    if status.success() {
        return Ok(out.text());
    }
    let said = err.text();
    let why = said.lines().rev().find(|line| !line.trim().is_empty());
    Err(why.map_or_else(|| format!("{name}: {status}"), |w| w.trim().to_owned()))
}

/// Starts a program that nobody waits for.
pub(crate) fn start(program: &Path, args: &[impl AsRef<OsStr>], folder: &Path) -> io::Result<()> {
    let mut command = Command::new(program);
    command
        .args(args)
        .current_dir(folder)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    outlive(&mut command).map(drop)
}

/// Starts a program that goes on when this one ends, as its caller may or may not see.
pub(crate) fn begin(program: &Path, args: &[&str]) -> io::Result<Child> {
    let mut command = Command::new(program);
    command
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    outlive(&mut command)
}

/// Spawns without a window, and outside the job this process may be in: a job can end all it holds, and what
/// is started here is to live on. A job that lets nobody out keeps the child.
#[cfg(windows)]
fn outlive(command: &mut Command) -> io::Result<Child> {
    use std::os::windows::process::CommandExt;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    const CREATE_BREAKAWAY_FROM_JOB: u32 = 0x0100_0000;
    const ERROR_ACCESS_DENIED: i32 = 5;
    match command
        .creation_flags(CREATE_NO_WINDOW | CREATE_BREAKAWAY_FROM_JOB)
        .spawn()
    {
        Err(e) if e.raw_os_error() == Some(ERROR_ACCESS_DENIED) => {
            command.creation_flags(CREATE_NO_WINDOW).spawn()
        }
        done => done,
    }
}

#[cfg(unix)]
fn outlive(command: &mut Command) -> io::Result<Child> {
    use std::os::unix::process::CommandExt;
    command.process_group(0).spawn()
}

#[derive(Clone, Default)]
struct Said(Arc<Mutex<Vec<u8>>>);

impl Said {
    fn read(&self, mut pipe: impl Read + Send + 'static) -> std::thread::JoinHandle<()> {
        let said = self.0.clone();
        std::thread::spawn(move || {
            let mut buffer = [0; 4096];
            while let Ok(read @ 1..) = pipe.read(&mut buffer) {
                let mut said = said.lock().unwrap_or_else(PoisonError::into_inner);
                let room = SAID.saturating_sub(said.len()).min(read);
                said.extend_from_slice(&buffer[..room]);
            }
        })
    }

    fn text(&self) -> String {
        let said = self.0.lock().unwrap_or_else(PoisonError::into_inner);
        String::from_utf8_lossy(&said).trim().to_owned()
    }
}
