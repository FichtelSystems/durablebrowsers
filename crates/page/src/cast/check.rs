//! The live picture of a session where a stored secret was filled. A frame is shown when the page drew no
//! secret before it came and draws none after. The next frame comes only when this one was taken, so a page
//! that takes long to look at has fewer of them and no queue.

use std::time::Duration;

use super::Frame;
use crate::Page;
use crate::secret::Drawn;

/// The pause before a page that did not answer is asked again.
const AGAIN: Duration = Duration::from_secs(1);

#[derive(Default)]
pub(super) struct Check {
    /// The newest frame that was not looked at, with Chrome's names for it and for those it took the place of.
    next: Option<(Frame, Vec<i64>)>,
    runs: bool,
    /// The last look found no secret.
    clear: bool,
}

impl Check {
    pub(super) fn forget(&mut self) {
        self.next = None;
    }
}

impl Page {
    /// Shows a frame once the page was looked at.
    pub(super) fn check_frame(&self, frame: Frame, name: i64) {
        let runs = {
            let check = &mut self.parts().cast.lock().check;
            let older = check.next.take();
            let mut names = older.map(|(_, names)| names).unwrap_or_default();
            names.push(name);
            check.next = Some((frame, names));
            std::mem::replace(&mut check.runs, true)
        };
        if !runs {
            let page = self.clone();
            tokio::spawn(async move { page.check_frames().await });
        }
    }

    async fn check_frames(&self) {
        loop {
            let next = {
                let check = &mut self.parts().cast.lock().check;
                let next = check.next.take();
                check.runs = next.is_some();
                next
            };
            let Some((frame, names)) = next else { return };
            let drawn = self.secret_drawn().await;
            let clear = drawn == Drawn::No;
            let before = {
                let check = &mut self.parts().cast.lock().check;
                std::mem::replace(&mut check.clear, clear)
            };
            if clear && before {
                self.show_frame(frame, names);
                continue;
            }
            self.keep_back(names);
            if clear {
                self.cast_anew();
            } else if drawn == Drawn::Silent {
                self.catch_up(AGAIN);
            }
        }
    }
}
