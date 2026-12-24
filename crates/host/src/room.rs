//! How many browsers run at once. A call that finds no room puts the one to sleep that nobody has used the
//! longest, and otherwise waits in line.

use std::sync::Arc;
use std::time::Duration;

use page::{Error, Kind};
use parking_lot::Mutex;
use tokio::sync::{OwnedSemaphorePermit, Semaphore};
use tokio::time::{Instant, timeout};

use crate::session::Session;
use crate::{Host, Result};

/// A browser that hangs takes long to end. After this another one makes room.
const SLOW: Duration = Duration::from_secs(10);

pub(crate) struct Room {
    places: Arc<Semaphore>,
    size: Arc<Mutex<Size>>,
    /// Held while a browser is put to sleep to make room.
    making: Arc<tokio::sync::Mutex<()>>,
}

struct Size {
    places: usize,
    /// Places that go once their browsers have ended.
    owed: usize,
}

/// A place is taken until this is dropped.
pub(crate) struct Place {
    permit: Option<OwnedSemaphorePermit>,
    size: Arc<Mutex<Size>>,
}

impl Room {
    pub(crate) fn new(places: u32) -> Room {
        let places = places.max(1) as usize;
        Room {
            places: Arc::new(Semaphore::new(places)),
            size: Arc::new(Mutex::new(Size { places, owed: 0 })),
            making: Arc::default(),
        }
    }

    pub(crate) fn resize(&self, places: u32) {
        let places = places.max(1) as usize;
        let mut size = self.size.lock();
        if places > size.places {
            let more = places - size.places;
            let forgiven = more.min(size.owed);
            size.owed -= forgiven;
            self.places.add_permits(more - forgiven);
        } else {
            let fewer = size.places - places;
            size.owed += fewer - self.places.forget_permits(fewer);
        }
        size.places = places;
    }

    fn try_enter(&self) -> Option<Place> {
        self.places
            .clone()
            .try_acquire_owned()
            .ok()
            .map(|p| self.place(p))
    }

    fn place(&self, permit: OwnedSemaphorePermit) -> Place {
        Place {
            permit: Some(permit),
            size: self.size.clone(),
        }
    }
}

impl Drop for Place {
    fn drop(&mut self) {
        let mut size = self.size.lock();
        if size.owed > 0
            && let Some(permit) = self.permit.take()
        {
            size.owed -= 1;
            permit.forget();
        }
    }
}

impl Host {
    /// A place for one more browser.
    pub(crate) async fn room(&self, until: Instant) -> Result<Place> {
        let room = &self.0.room;
        if let Some(place) = room.try_enter() {
            return Ok(place);
        }
        let began = Instant::now();
        let until = until.min(began + self.0.times.line);
        let next = room.places.clone().acquire_owned();
        tokio::pin!(next);
        loop {
            // One at a time, however many wait: the place that it leaves may be enough.
            if let Ok(alone) = room.making.clone().try_lock_owned()
                && let Some(session) = self.idle_longest(began.elapsed() > self.0.times.line / 2)
            {
                let host = self.clone();
                tokio::spawn(async move {
                    let resting = tokio::spawn(async move {
                        let why = "it made room for another browser";
                        host.rest(&session, why).await;
                    });
                    let _ = timeout(SLOW, resting).await;
                    drop(alone);
                });
            }
            // One that is used now may be left alone a moment later.
            if let Ok(Ok(permit)) = timeout(Duration::from_secs(1), &mut next).await {
                return Ok(room.place(permit));
            }
            if Instant::now() >= until {
                let live = room.size.lock().places;
                return Err(Error::new(
                    Kind::Busy,
                    format!(
                        "All {live} browsers this computer may run are in use. Call again in a minute, or close \
                         one you do not need any more with browser_close."
                    ),
                ));
            }
        }
    }

    /// The running browser that was not used for the longest time, if one may be put to sleep. When it is
    /// `urgent`, one of an agent that thinks between two calls may too: it wakes in a moment, and the one that
    /// waits would be turned away.
    pub(crate) fn idle_longest(&self, urgent: bool) -> Option<Arc<Session>> {
        let fresh = match urgent {
            true => self.0.times.fresh / 12,
            false => self.0.times.fresh,
        };
        let before = store::now() - fresh.as_millis() as i64;
        let sessions = self.0.sessions.lock();
        sessions
            .values()
            .filter_map(|s| {
                let state = s.state();
                let idle =
                    state.runtime.is_some() && state.doing.is_none() && state.row.used < before;
                idle.then(|| (state.row.used, s.clone()))
            })
            .min_by_key(|(used, _)| *used)
            .map(|(_, session)| session)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_room_grows_and_shrinks_while_it_is_used() {
        let room = Room::new(2);
        let one = room.try_enter().unwrap();
        let two = room.try_enter().unwrap();
        assert!(room.try_enter().is_none());
        room.resize(1);
        drop(one);
        assert!(room.try_enter().is_none(), "one place is left, and taken");
        drop(two);
        let one = room.try_enter().unwrap();
        assert!(room.try_enter().is_none());
        room.resize(3);
        let two = room.try_enter().unwrap();
        let three = room.try_enter().unwrap();
        assert!(room.try_enter().is_none());
        // Smaller, and larger again before anybody left.
        room.resize(1);
        room.resize(3);
        drop((one, two, three));
        let all: Vec<_> = std::iter::from_fn(|| room.try_enter()).collect();
        assert_eq!(all.len(), 3);
    }
}
