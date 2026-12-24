//! The live picture, only while somebody watches. All viewers of a tab share one screencast at the widest
//! width any of them asked for, and each gets the newest frame, never a queue: a viewer that is slow misses
//! frames, and Chrome sends the next only when the last was taken.

use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicU32, AtomicU64, Ordering};
use std::time::{Duration, Instant};

use parking_lot::Mutex;
use tokio::sync::{Notify, watch};

use crate::{Page, Tabs};

mod check;
mod chrome;

use chrome::sync;
pub(crate) use chrome::{
    detached, draws_old_document, hush, listen, new_document, old_document_gone,
};

/// How long a frame waits for a viewer before Chrome may send the next all the same: a viewer that hangs
/// must not stop the picture for the others.
const UNTAKEN: Duration = Duration::from_millis(if cfg!(test) { 300 } else { 2_000 });

/// One picture of a tab.
#[derive(Clone)]
pub struct Frame {
    pub jpeg: Arc<[u8]>,
    /// The page's size in CSS pixels, not the picture's.
    pub width: u32,
    pub height: u32,
    /// Grows with every frame, whatever tab it is of.
    pub n: u64,
    pub at: Instant,
}

#[derive(Default)]
pub(crate) struct State {
    viewers: HashMap<u64, Wish>,
    /// The width the screencast runs at, 0 for none.
    running: u32,
    /// A task brings the screencast to what is wanted.
    syncing: bool,
    /// It has to begin anew, to send the page as it is now.
    anew: bool,
    /// Pictures being taken: what they do to the view is not shown.
    hushed: usize,
    /// Frames were kept back, so the newest one may be missing.
    missed: bool,
    /// How often in a row a new screencast had the wrong size.
    strikes: u8,
    /// Frames of the document before are not shown until then: it had a secret.
    old_until: Option<tokio::time::Instant>,
    check: check::Check,
    latest: Option<Frame>,
    /// Frames Chrome waits to hear about: their number, Chrome's name for them, and when they came.
    owed: Vec<(u64, i64, Instant)>,
    /// When Chrome was, or will be, told of the last one.
    told: Option<Instant>,
    changed: Arc<Notify>,
}

/// What a viewer asked for: how wide, and how much time between two frames.
#[derive(Clone, Copy)]
struct Wish {
    width: u32,
    pause: Duration,
}

/// One viewer of the selected tab. Dropped, it watches no more.
pub struct Cast {
    selection: watch::Receiver<Page>,
    width: AtomicU32,
    pause: Duration,
    seat: Mutex<Seat>,
    /// The last frame that `next` gave.
    seen: u64,
}

/// A viewer's place at one tab.
struct Seat {
    page: Page,
    id: u64,
}

impl Seat {
    fn take(page: Page, wish: Wish) -> Seat {
        static NEXT: AtomicU64 = AtomicU64::new(1);
        let id = NEXT.fetch_add(1, Ordering::Relaxed);
        page.parts().cast.lock().viewers.insert(id, wish);
        sync(&page);
        Seat { page, id }
    }
}

impl Drop for Seat {
    fn drop(&mut self) {
        self.page.parts().cast.lock().viewers.remove(&self.id);
        sync(&self.page);
    }
}

impl Tabs {
    /// The live picture of the selected tab, also when another one is selected later.
    pub fn cast(&self, width: u32) -> Cast {
        self.cast_slowly(width, Duration::ZERO)
    }

    /// [`cast`](Tabs::cast) with a pause between two frames, when nobody watches who wants more.
    pub fn cast_slowly(&self, width: u32, pause: Duration) -> Cast {
        let selection = self.selection();
        let page = selection.borrow().clone();
        let width = width.max(1);
        Cast {
            selection,
            seat: Mutex::new(Seat::take(page, Wish { width, pause })),
            width: width.into(),
            pause,
            seen: 0,
        }
    }
}

impl Cast {
    /// The next frame that is newer than the last one this gave: at once when there is one, else when the page
    /// changes. `None` when the session's tabs are gone. It can be dropped while it waits.
    pub async fn next(&mut self) -> Option<Frame> {
        loop {
            let page = self.follow();
            if page.conn().is_closed() {
                return None;
            }
            tokio::select! {
                biased;
                moved = self.selection.changed() => moved.ok()?,
                () = page.conn().closed() => return None,
                frame = page.frame_after(self.seen) => {
                    self.seen = frame.n;
                    page.frame_taken();
                    return Some(frame);
                }
            }
        }
    }

    /// The newest frame, if there is one, for a viewer that comes. `next` gives it too.
    pub fn latest(&self) -> Option<Frame> {
        self.follow().newest_frame()
    }

    /// Asks for another width from now on.
    pub fn set_width(&self, width: u32) {
        let width = width.max(1);
        self.width.store(width, Ordering::Relaxed);
        let page = self.follow();
        let id = self.seat.lock().id;
        let pause = self.pause;
        let mut state = page.parts().cast.lock();
        state.viewers.insert(id, Wish { width, pause });
        drop(state);
        sync(&page);
    }

    /// Moves to the tab that is selected now, and says which one it is.
    fn follow(&self) -> Page {
        let page = self.selection.borrow().clone();
        let mut seat = self.seat.lock();
        if !seat.page.same(&page) {
            let width = self.width.load(Ordering::Relaxed);
            let pause = self.pause;
            *seat = Seat::take(page.clone(), Wish { width, pause });
        }
        page
    }
}

impl Page {
    fn newest_frame(&self) -> Option<Frame> {
        if self.secret_shown() {
            return None;
        }
        self.parts().cast.lock().latest.clone()
    }

    async fn frame_after(&self, seen: u64) -> Frame {
        let changed = self.parts().cast.lock().changed.clone();
        loop {
            let next = changed.notified();
            tokio::pin!(next);
            // Registered before the look, so that a frame right after it is not missed.
            next.as_mut().enable();
            if let Some(frame) = self.newest_frame().filter(|f| f.n > seen) {
                return frame;
            }
            next.await;
        }
    }
}
