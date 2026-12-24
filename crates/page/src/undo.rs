//! Putting a page back as it was, whatever became of the call that changed it.

use std::time::Duration;

use futures::future::BoxFuture;

/// How long putting back may take: a page that hangs does not hold it for good.
const LIMIT: Duration = Duration::from_secs(10);

/// Work that is done when it is asked for, or when this is dropped because the caller hung up.
pub(crate) struct Undo(Option<BoxFuture<'static, ()>>);

impl Undo {
    pub(crate) fn new(work: impl Future<Output = ()> + Send + 'static) -> Undo {
        Undo(Some(Box::pin(work)))
    }

    /// Does it now, on a task of its own, so that a caller that hangs up meanwhile does not stop it.
    pub(crate) async fn now(mut self) {
        if let Some(task) = self.start() {
            let _ = task.await;
        }
    }

    /// What was done stays.
    pub(crate) fn forget(mut self) {
        self.0 = None;
    }

    fn start(&mut self) -> Option<tokio::task::JoinHandle<()>> {
        let work = self.0.take()?;
        let runtime = tokio::runtime::Handle::try_current().ok()?;
        Some(runtime.spawn(async move {
            let _ = tokio::time::timeout(LIMIT, work).await;
        }))
    }
}

impl Drop for Undo {
    fn drop(&mut self) {
        self.start();
    }
}
