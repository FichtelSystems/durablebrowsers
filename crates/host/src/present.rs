//! Which runs of a program are there now. A browser whose run is there is nobody else's; one whose run ended
//! is taken over by the next run in the same project.

use std::collections::HashMap;
use std::sync::Arc;

use parking_lot::Mutex;

use crate::Host;

#[derive(Default)]
pub(crate) struct Present(Arc<Mutex<HashMap<String, usize>>>);

/// A run is there for as long as this is held.
pub struct Presence {
    all: Arc<Mutex<HashMap<String, usize>>>,
    instance: String,
}

impl Present {
    pub(crate) fn has(&self, instance: &str) -> bool {
        self.0.lock().contains_key(instance)
    }

    fn enter(&self, instance: &str) -> Presence {
        *self.0.lock().entry(instance.to_string()).or_default() += 1;
        Presence {
            all: self.0.clone(),
            instance: instance.to_string(),
        }
    }
}

impl Drop for Presence {
    fn drop(&mut self) {
        let mut all = self.all.lock();
        if let Some(count) = all.get_mut(&self.instance) {
            *count -= 1;
            if *count == 0 {
                all.remove(&self.instance);
            }
        }
    }
}

impl Host {
    /// Says that a run of a program is there, until the answer is dropped.
    pub fn present(&self, instance: &str) -> Presence {
        self.0.present.enter(instance)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_run_is_there_until_its_last_connection_ends() {
        let present = Present::default();
        let one = present.enter("a");
        // A new connection comes before the old one is seen to have ended.
        let two = present.enter("a");
        drop(one);
        assert!(present.has("a") && !present.has("b"));
        drop(two);
        assert!(!present.has("a"));
    }
}
