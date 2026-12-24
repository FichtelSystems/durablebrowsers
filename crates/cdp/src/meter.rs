use std::future::Future;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{Duration, Instant};

tokio::task_local! {
    static METER: Meter;
}

/// Counts the calls to the browser made inside a future, and the time spent waiting for them: what is
/// left of the whole time is our own. Calls of a task spawned inside are not counted.
#[derive(Clone, Default)]
pub struct Meter(Arc<Counts>);

#[derive(Default)]
struct Counts {
    calls: AtomicU64,
    nanos: AtomicU64,
}

impl Meter {
    pub async fn measure<F: Future>(&self, future: F) -> F::Output {
        METER.scope(self.clone(), future).await
    }

    pub fn calls(&self) -> u64 {
        self.0.calls.load(Ordering::Relaxed)
    }

    pub fn waited(&self) -> Duration {
        Duration::from_nanos(self.0.nanos.load(Ordering::Relaxed))
    }
}

pub(crate) struct Metered {
    meter: Meter,
    began: Instant,
}

pub(crate) fn begin() -> Option<Metered> {
    METER
        .try_with(|meter| Metered {
            meter: meter.clone(),
            began: Instant::now(),
        })
        .ok()
}

impl Drop for Metered {
    fn drop(&mut self) {
        let nanos = u64::try_from(self.began.elapsed().as_nanos()).unwrap_or(u64::MAX);
        self.meter.0.calls.fetch_add(1, Ordering::Relaxed);
        self.meter.0.nanos.fetch_add(nanos, Ordering::Relaxed);
    }
}
