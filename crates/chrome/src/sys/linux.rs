#![allow(unsafe_code)] // fork, prctl, waitid and kill have no safe form in std.

use std::collections::HashMap;
use std::ffi::OsString;
use std::io::{self, BufRead, BufReader};
use std::os::fd::AsRawFd;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};
use std::sync::{LazyLock, mpsc};
use std::time::{Duration, Instant, SystemTime};

use parking_lot::Mutex;

use super::Started;
use crate::folder::{Proc, retitled};

/// The browser's process.
pub(crate) struct Child {
    pid: u32,
    state: Mutex<(std::process::Child, Option<ExitStatus>)>,
}

impl Child {
    pub(crate) fn pid(&self) -> u32 {
        self.pid
    }

    /// Blocks until the process has ended. The lock is taken only then, so that `kill` always gets it.
    pub(crate) fn wait(&self) -> ExitStatus {
        loop {
            // SAFETY: `info` outlives the call. WNOWAIT leaves the process a zombie, so its number stays
            // its own until `state` is locked and it is taken below.
            let ended = unsafe {
                let mut info: libc::siginfo_t = std::mem::zeroed();
                libc::waitid(
                    libc::P_PID,
                    self.pid,
                    &mut info,
                    libc::WEXITED | libc::WNOWAIT,
                )
            };
            if ended == 0 || io::Error::last_os_error().kind() != io::ErrorKind::Interrupted {
                break;
            }
        }
        let mut state = self.state.lock();
        if let Some(status) = state.1 {
            return status;
        }
        let status = state.0.wait().unwrap_or_default();
        state.1 = Some(status);
        status
    }

    pub(crate) fn kill(&self) {
        let mut state = self.state.lock();
        if state.1.is_none() {
            let _ = state.0.kill();
        }
    }
}

type Start = Box<dyn FnOnce() + Send>;

/// The system ends a browser with the thread that started it, not with the process, so one thread that
/// never ends starts them all.
static STARTER: LazyLock<Mutex<mpsc::Sender<Start>>> = LazyLock::new(|| {
    let (tx, rx) = mpsc::channel::<Start>();
    let starter = std::thread::Builder::new().name("chrome-start".into());
    let _ = starter.spawn(move || rx.into_iter().for_each(|start| start()));
    Mutex::new(tx)
});

pub(crate) fn start(program: &Path, args: Vec<OsString>) -> io::Result<Started> {
    let (tx, rx) = mpsc::channel();
    let program = program.to_path_buf();
    let job = Box::new(move || {
        let _ = tx.send(start_here(&program, &args));
    });
    // A thread that could not be made drops the job, and `tx` with it.
    let _ = STARTER.lock().send(job);
    rx.recv().map_err(io::Error::other)?
}

fn start_here(program: &Path, args: &[OsString]) -> io::Result<Started> {
    let (browser_reads, write) = io::pipe()?;
    let (read, browser_writes) = io::pipe()?;
    let (said, stderr) = io::pipe()?;
    // Command tells a failed start over a pipe of its own, which must not get the numbers 3 and 4.
    let mut taken = Vec::new();
    loop {
        let file = std::fs::File::open("/dev/null")?;
        if file.as_raw_fd() > 4 {
            break;
        }
        taken.push(file);
    }

    let mut command = Command::new(program);
    command
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(stderr);
    let (from, to) = (browser_reads.as_raw_fd(), browser_writes.as_raw_fd());
    let parent = std::process::id();
    // SAFETY: between fork and exec only calls that are allowed there run, on descriptors that are open:
    // both pipes live until after `spawn`.
    unsafe {
        command.pre_exec(move || {
            let checked = |result: libc::c_int| match result {
                -1 => Err(io::Error::last_os_error()),
                fd => Ok(fd),
            };
            // Away from 3 and 4 first, as one of them may be the other's number.
            let from = checked(libc::fcntl(from, libc::F_DUPFD_CLOEXEC, 10))?;
            let to = checked(libc::fcntl(to, libc::F_DUPFD_CLOEXEC, 10))?;
            checked(libc::dup2(from, 3))?;
            checked(libc::dup2(to, 4))?;
            checked(libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGKILL))?;
            // The daemon ended before the line above: nobody would end this browser.
            if libc::getppid() as u32 != parent {
                return Err(io::Error::from_raw_os_error(libc::ESRCH));
            }
            Ok(())
        });
    }
    let child = command.spawn()?;
    Ok(Started {
        child: Child {
            pid: child.id(),
            state: Mutex::new((child, None)),
        },
        read,
        write,
        said,
    })
}

/// Each start asks for it (`PR_SET_PDEATHSIG`).
pub(crate) fn end_with_us() -> io::Result<()> {
    Ok(())
}

/// Where a browser may be, best first.
pub(crate) fn places() -> Vec<PathBuf> {
    let path = std::env::var_os("PATH").unwrap_or_default();
    // A service has a short PATH.
    let folders: Vec<PathBuf> = std::env::split_paths(&path)
        .chain(["/usr/local/bin", "/usr/bin", "/snap/bin"].map(PathBuf::from))
        .collect();
    let mut places = Vec::new();
    for name in [
        "google-chrome",
        "google-chrome-stable",
        "chromium",
        "chromium-browser",
    ] {
        places.extend(folders.iter().map(|folder| folder.join(name)));
        if name == "google-chrome-stable" {
            places.push("/opt/google/chrome/google-chrome".into());
        }
    }
    places
}

type Versions = HashMap<(PathBuf, Option<SystemTime>), Option<String>>;

/// The program is asked, once for each state of its file.
pub(crate) fn version_of(program: &Path, changed: Option<SystemTime>) -> Option<String> {
    static KNOWN: LazyLock<Mutex<Versions>> = LazyLock::new(Mutex::default);
    let key = (program.to_path_buf(), changed);
    if let Some(known) = KNOWN.lock().get(&key) {
        return known.clone();
    }
    let version = ask_version(program);
    KNOWN.lock().insert(key, version.clone());
    version
}

fn ask_version(program: &Path) -> Option<String> {
    let mut child = Command::new(program)
        .arg("--version")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;
    let until = Instant::now() + Duration::from_millis(1500);
    while child.try_wait().ok()?.is_none() {
        if Instant::now() > until {
            let _ = child.kill();
            let _ = child.wait();
            return None;
        }
        std::thread::sleep(Duration::from_millis(10));
    }
    let mut line = String::new();
    BufReader::new(child.stdout.take()?)
        .read_line(&mut line)
        .ok()?;
    crate::find::version_in(&line)
}

pub(crate) fn processes() -> io::Result<Vec<Proc>> {
    let mut found = Vec::new();
    for entry in std::fs::read_dir("/proc")?.flatten() {
        let Some(pid) = entry.file_name().to_str().and_then(|n| n.parse().ok()) else {
            continue;
        };
        // One that ended meanwhile is none.
        if let Some(stat) = stat(pid) {
            found.push(Proc {
                pid,
                parent: stat.parent,
                created: stat.created,
                args: command_line(pid),
            });
        }
    }
    Ok(found)
}

struct Stat {
    parent: u32,
    created: u64,
    ticks: u64,
}

fn stat(pid: u32) -> Option<Stat> {
    let text = std::fs::read_to_string(format!("/proc/{pid}/stat")).ok()?;
    // The name before it may hold spaces and brackets.
    let fields: Vec<&str> = text[text.rfind(')')? + 1..].split_whitespace().collect();
    // A process that ended and waits for its parent holds nothing any more.
    if matches!(*fields.first()?, "Z" | "X") {
        return None;
    }
    let number = |i: usize| fields.get(i)?.parse::<u64>().ok();
    Some(Stat {
        parent: number(1)? as u32,
        created: number(19)?,
        ticks: number(11)? + number(12)?,
    })
}

fn command_line(pid: u32) -> Vec<String> {
    let data = std::fs::read(format!("/proc/{pid}/cmdline")).unwrap_or_default();
    let text = String::from_utf8_lossy(&data);
    let text = text.trim_end_matches('\0');
    if text.is_empty() {
        // A thread of the kernel, which is nobody's browser.
        return vec![String::new()];
    }
    if !text.contains('\0') && text.contains(" --") {
        return retitled(text);
    }
    text.split('\0').map(str::to_string).collect()
}

/// Ends the process unless it is another one by now; false when it is gone.
pub(crate) fn end(pid: u32, created: u64, same: &dyn Fn(&[String]) -> bool) -> io::Result<bool> {
    if stat(pid).is_none_or(|s| s.created != created) || !same(&command_line(pid)) {
        return Ok(false);
    }
    // SAFETY: a call with two numbers.
    if unsafe { libc::kill(pid as libc::pid_t, libc::SIGKILL) } == 0 {
        return Ok(true);
    }
    match io::Error::last_os_error() {
        e if e.raw_os_error() == Some(libc::ESRCH) => Ok(false),
        e => Err(e),
    }
}

/// Chrome's files are not opened alone here.
pub(crate) fn open_elsewhere(_file: &Path) -> io::Result<bool> {
    Ok(false)
}

/// Removes the lock that a browser on a computer of another name left, a container's before this one:
/// Chrome does not start on it. Only when no process holds the folder. True when there was one.
pub(crate) fn unlock(folder: &Path) -> bool {
    let lock = std::fs::remove_file(folder.join("SingletonLock")).is_ok();
    let _ = std::fs::remove_file(folder.join("SingletonSocket"));
    let _ = std::fs::remove_file(folder.join("SingletonCookie"));
    lock
}

/// The memory nobody shares with it, and the processor time so far.
pub(crate) fn usage(pid: u32, created: u64) -> Option<(u64, Duration)> {
    let stat = stat(pid).filter(|s| s.created == created)?;
    let status = std::fs::read_to_string(format!("/proc/{pid}/status")).ok()?;
    // SAFETY: a call with a number.
    let per_second = unsafe { libc::sysconf(libc::_SC_CLK_TCK) }.max(1) as f64;
    Some((
        kilobytes(&status, "RssAnon:")?,
        Duration::from_secs_f64(stat.ticks as f64 / per_second),
    ))
}

pub(crate) fn total_memory() -> u64 {
    let info = std::fs::read_to_string("/proc/meminfo").unwrap_or_default();
    kilobytes(&info, "MemTotal:").unwrap_or(0)
}

/// The value of a line "Name:   12 kB", in bytes.
fn kilobytes(text: &str, name: &str) -> Option<u64> {
    let line = text.lines().find_map(|line| line.strip_prefix(name))?;
    let number: u64 = line.split_whitespace().next()?.parse().ok()?;
    Some(number * 1024)
}
