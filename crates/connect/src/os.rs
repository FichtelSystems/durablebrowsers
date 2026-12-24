//! The real machine.

use std::fs;
use std::io::{self, Write};
use std::path::Path;
use std::process::Stdio;
use std::sync::atomic::{AtomicU32, Ordering};
use std::time::Duration;

use futures::future::BoxFuture;
use tokio::io::AsyncWriteExt;
use tokio::process::Command;
use tokio::time::timeout;

use crate::heard::Heard;
use crate::system::{Cmd, System, Talk};
use crate::text::{file_name, last_line};

/// How long the pipes of a program that has ended are read on.
const LAST_WORDS: Duration = Duration::from_secs(2);
/// More than any config of Claude Code.
const MOST: usize = 256 << 20;

pub struct Os;

fn command(cmd: &Cmd) -> Command {
    let mut command = Command::new(&cmd.program);
    command
        .args(&cmd.args)
        .envs(cmd.env.iter().map(|(name, value)| (name, value)))
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .kill_on_drop(true);
    if let Some(dir) = &cmd.dir {
        command.current_dir(dir);
    }
    #[cfg(windows)]
    {
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
    }
    command
}

async fn run(cmd: Cmd, limit: Duration) -> Result<Vec<u8>, String> {
    let name = file_name(&cmd.program).to_owned();
    let mut child = command(&cmd)
        .spawn()
        .map_err(|e| format!("{name} did not start: {e}"))?;
    let (Some(mut input), Some(output), Some(errors)) =
        (child.stdin.take(), child.stdout.take(), child.stderr.take())
    else {
        return Err(format!("{name} has no pipes"));
    };
    let output = Heard::new(output, MOST);
    let errors = Heard::new(errors, 64 * 1024);
    let end = async {
        // A program that does not read its input to the end is no failure.
        let _ = input.write_all(&cmd.input).await;
        drop(input);
        child.wait().await
    };
    let status = match timeout(limit, end).await {
        Ok(status) => status.map_err(|e| format!("{name}: {e}"))?,
        Err(_) => {
            let _ = child.start_kill();
            return Err(format!(
                "{name} did not end within {} seconds",
                limit.as_secs()
            ));
        }
    };
    if status.success() {
        return Ok(output.all(LAST_WORDS).await);
    }
    let said = last_line(&errors.all(LAST_WORDS).await);
    Err(if said.is_empty() {
        format!("{name} failed ({status})")
    } else {
        format!("{name} failed: {said}")
    })
}

impl System for Os {
    fn windows(&self) -> bool {
        cfg!(windows)
    }

    fn run(&self, cmd: Cmd, limit: Duration) -> BoxFuture<'_, Result<Vec<u8>, String>> {
        Box::pin(run(cmd, limit))
    }

    fn talk(&self, cmd: Cmd) -> Result<Talk, String> {
        let name = file_name(&cmd.program);
        let mut child = command(&cmd)
            .spawn()
            .map_err(|e| format!("{name} did not start: {e}"))?;
        match (child.stdin.take(), child.stdout.take(), child.stderr.take()) {
            (Some(input), Some(output), Some(errors)) => Ok(Talk {
                input: Box::new(input),
                output: Box::new(output),
                errors: Box::new(errors),
                program: Some(child),
            }),
            _ => Err(format!("{name} has no pipes")),
        }
    }

    fn read(&self, path: &str) -> io::Result<Vec<u8>> {
        fs::read(path)
    }

    fn write(&self, path: &str, data: &[u8], private: bool) -> io::Result<()> {
        static COUNT: AtomicU32 = AtomicU32::new(0);
        let path = Path::new(path);
        let folder = path.parent().ok_or(io::ErrorKind::InvalidInput)?;
        make_folder(folder)?;
        let name = path.file_name().unwrap_or_default().to_string_lossy();
        let count = COUNT.fetch_add(1, Ordering::Relaxed);
        let beside = folder.join(format!(".{name}.{}.{count}", std::process::id()));
        let written = write_new(&beside, data, private).and_then(|()| fs::rename(&beside, path));
        if written.is_err() {
            let _ = fs::remove_file(&beside);
        }
        written
    }

    fn remove(&self, path: &str) -> io::Result<()> {
        let gone = if Path::new(path).is_dir() {
            fs::remove_dir(path)
        } else {
            fs::remove_file(path)
        };
        match gone {
            Err(e) if e.kind() != io::ErrorKind::NotFound => Err(e),
            _ => Ok(()),
        }
    }

    fn exists(&self, path: &str) -> bool {
        Path::new(path).exists()
    }

    fn find(&self, name: &str) -> Option<String> {
        let endings: &[&str] = if cfg!(windows) {
            &[".exe", ".cmd", ".bat"]
        } else {
            &[""]
        };
        let path = std::env::var_os("PATH")?;
        std::env::split_paths(&path)
            .filter(|folder| folder.is_absolute())
            .flat_map(|folder| {
                endings
                    .iter()
                    .map(move |end| folder.join(format!("{name}{end}")))
            })
            .find(|file| file.is_file())
            .map(|file| file.to_string_lossy().into_owned())
    }

    fn var(&self, name: &str) -> Option<String> {
        std::env::var(name).ok().filter(|value| !value.is_empty())
    }

    fn home(&self) -> String {
        std::env::home_dir()
            .unwrap_or_default()
            .to_string_lossy()
            .into_owned()
    }
}

#[cfg(unix)]
fn make_folder(folder: &Path) -> io::Result<()> {
    use std::os::unix::fs::DirBuilderExt;
    fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(folder)
}

#[cfg(not(unix))]
fn make_folder(folder: &Path) -> io::Result<()> {
    fs::create_dir_all(folder)
}

/// On Windows a private file is closed to others by the access list of the data folder, which it inherits.
fn write_new(path: &Path, data: &[u8], private: bool) -> io::Result<()> {
    let _ = fs::remove_file(path);
    let mut options = fs::OpenOptions::new();
    options.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(if private { 0o600 } else { 0o644 });
    }
    #[cfg(not(unix))]
    let _ = private;
    let mut file = options.open(path)?;
    file.write_all(data)?;
    file.sync_all()
}
