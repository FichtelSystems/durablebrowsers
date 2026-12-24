//! What a program prints, read beside everything else so that a full pipe never stops it.

use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use tokio::io::{AsyncRead, AsyncReadExt};
use tokio::task::JoinHandle;
use tokio::time::timeout;

pub(crate) struct Heard {
    bytes: Arc<Mutex<Vec<u8>>>,
    reading: JoinHandle<()>,
}

impl Heard {
    /// Keeps the first `most` bytes and reads the rest away.
    pub(crate) fn new(mut from: impl AsyncRead + Send + Unpin + 'static, most: usize) -> Heard {
        let bytes: Arc<Mutex<Vec<u8>>> = Arc::default();
        let into = bytes.clone();
        let reading = tokio::spawn(async move {
            let mut part = [0; 8192];
            while let Ok(n @ 1..) = from.read(&mut part).await {
                let mut into = into.lock().unwrap_or_else(PoisonError::into_inner);
                let room = most.saturating_sub(into.len()).min(n);
                into.extend_from_slice(&part[..room]);
            }
        });
        Heard { bytes, reading }
    }

    /// All of it. The pipe may stay open longer than the program: `wsl.exe` hands its own to processes in
    /// the distribution, so the end is waited for only so long.
    pub(crate) async fn all(mut self, wait: Duration) -> Vec<u8> {
        let _ = timeout(wait, &mut self.reading).await;
        std::mem::take(&mut *self.bytes.lock().unwrap_or_else(PoisonError::into_inner))
    }
}

impl Drop for Heard {
    fn drop(&mut self) {
        self.reading.abort();
    }
}
