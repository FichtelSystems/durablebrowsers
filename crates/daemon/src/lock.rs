//! One daemon a data folder: it holds `daemon.lock` there for as long as it lives, as 1.x does, so that no
//! two of any version ever work on one folder.

use std::fs::{File, OpenOptions, TryLockError};
use std::io;
use std::path::Path;
use std::time::Duration;

/// Held until dropped; the system lets go of it when the process ends, however it ends.
pub(crate) struct Lock(#[allow(dead_code)] File);

/// Takes the lock; `None` when another daemon has it.
pub(crate) fn take(data: &Path) -> io::Result<Option<Lock>> {
    let file = open(data)?;
    match file.try_lock() {
        Ok(()) => Ok(Some(Lock(file))),
        Err(TryLockError::WouldBlock) => Ok(None),
        Err(TryLockError::Error(e)) => Err(e),
    }
}

/// Takes the lock, also when somebody only looks at it right now, as `is_held` does.
pub(crate) async fn take_soon(data: &Path) -> io::Result<Option<Lock>> {
    for _ in 0..10 {
        if let Some(lock) = take(data)? {
            return Ok(Some(lock));
        }
        tokio::time::sleep(Duration::from_millis(20)).await;
    }
    take(data)
}

/// Whether a daemon holds the folder: one that starts or ends answers nothing yet, but it is there.
pub(crate) fn is_held(data: &Path) -> bool {
    matches!(take(data), Ok(None))
}

fn open(data: &Path) -> io::Result<File> {
    let mut options = OpenOptions::new();
    options.read(true).write(true).create(true).truncate(false);
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::mode(&mut options, 0o600);
    options.open(data.join("daemon.lock"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_folder_has_one_daemon_at_a_time() {
        let folder = tempfile::tempdir().unwrap();
        assert!(!is_held(folder.path()));
        let first = take(folder.path()).unwrap().expect("free");
        assert!(is_held(folder.path()) && take(folder.path()).unwrap().is_none());
        drop(first);
        assert!(take(folder.path()).unwrap().is_some());
    }

    #[tokio::test]
    async fn a_glance_at_the_lock_keeps_no_daemon_from_starting() {
        let folder = tempfile::tempdir().unwrap();
        let glance = take(folder.path()).unwrap().expect("free");
        let start = tokio::spawn({
            let data = folder.path().to_path_buf();
            async move { take_soon(&data).await.unwrap().is_some() }
        });
        tokio::time::sleep(Duration::from_millis(50)).await;
        drop(glance);
        assert!(start.await.unwrap());
        let _held = take(folder.path()).unwrap().expect("free");
        assert!(take_soon(folder.path()).await.unwrap().is_none());
    }
}
