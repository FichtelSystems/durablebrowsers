//! Which step comes next. A step is taken only when it can help the cause.

use std::time::Duration;

use super::Cause;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Step {
    /// The same start after a moment.
    Again,
    /// Wait for who holds the folder, and end leftovers of our own.
    Free,
    /// A shared browser's folder made new.
    Fresh,
    /// Only the switches it cannot do without.
    Plain,
    /// The next installed browser.
    Next,
}

/// What is still to be tried.
pub(super) struct Steps {
    first: bool,
    updated: bool,
    again: bool,
    /// Leftovers of a failed start may hold the folder of the next, so more than once.
    free: u8,
    fresh: bool,
    plain: bool,
    others: usize,
}

impl Steps {
    pub(super) fn new(shared: bool, plain: bool, browsers: usize) -> Steps {
        Steps {
            first: true,
            updated: false,
            again: true,
            free: 2,
            fresh: shared,
            plain: !plain,
            others: browsers.saturating_sub(1),
        }
    }

    /// Whether an update explains the failure: once, and only one that an update can cause.
    pub(super) fn may_be_update(&mut self, cause: &Cause) -> bool {
        let first = !self.updated;
        let explains = matches!(cause, Cause::Program(_) | Cause::Ended(_) | Cause::Silent);
        self.updated |= explains;
        first && explains
    }

    pub(super) fn next(&mut self, cause: &Cause) -> Option<Step> {
        let order: &[Step] = match cause {
            Cause::NoBrowser => &[],
            Cause::Update => return Some(Step::Again),
            Cause::Program(_) => &[Step::Next],
            Cause::Folder(_) => &[Step::Fresh],
            Cause::Held(_) => &[Step::Free, Step::Fresh],
            Cause::Ended(_) => &[Step::Again, Step::Fresh, Step::Plain, Step::Next],
            // The same start would take the same time again, which the others need.
            Cause::Silent => &[Step::Fresh, Step::Plain, Step::Next],
        };
        let step = order.iter().copied().find(|step| self.take(*step))?;
        // The next browser gets all switches first, and fewer after that when there is time for it.
        if step == Step::Next {
            self.plain = *cause != Cause::Silent;
        }
        Some(step)
    }

    /// The folder did not come free.
    pub(super) fn not_free(&mut self) {
        self.free = 0;
    }

    fn take(&mut self, step: Step) -> bool {
        match step {
            Step::Again => std::mem::take(&mut self.again),
            Step::Fresh => std::mem::take(&mut self.fresh),
            Step::Plain => std::mem::take(&mut self.plain),
            Step::Free => {
                let left = self.free > 0;
                self.free = self.free.saturating_sub(1);
                left
            }
            Step::Next => {
                let left = self.others > 0;
                self.others = self.others.saturating_sub(1);
                left
            }
        }
    }

    /// How long the next start may take, so that a browser that never answers leaves time for the rest.
    /// The first gets most: a computer that is busy starts a sound browser slowly.
    pub(super) fn share(&mut self, limit: Duration, left: Duration) -> Duration {
        let others = u32::from(self.fresh) + u32::from(self.plain) + self.others as u32;
        let first = std::mem::take(&mut self.first);
        if first && others > 0 {
            return left.min(limit * 2 / 5);
        }
        left / (others + 1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn all(mut steps: Steps, cause: Cause) -> Vec<Step> {
        std::iter::from_fn(|| steps.next(&cause)).collect()
    }

    #[test]
    fn each_cause_has_the_steps_that_can_help_it() {
        use Step::*;
        let ended = || Cause::Ended("exit code: 1".into());
        let shared = || Steps::new(true, false, 2);
        let profile = || Steps::new(false, false, 1);
        assert_eq!(all(shared(), ended()), [Again, Fresh, Plain, Next, Plain]);
        assert_eq!(all(shared(), Cause::Silent), [Fresh, Plain, Next]);
        assert_eq!(all(shared(), Cause::Held("x".into())), [Free, Free, Fresh]);
        assert_eq!(all(shared(), Cause::Folder("x".into())), [Fresh]);
        assert_eq!(all(shared(), Cause::Program("x".into())), [Next]);
        assert_eq!(all(profile(), ended()), [Again, Plain]);
        assert_eq!(all(profile(), Cause::Held("x".into())), [Free, Free]);
        assert_eq!(all(profile(), Cause::Folder("x".into())), []);
    }

    #[test]
    fn an_update_explains_one_failure() {
        let mut steps = Steps::new(false, false, 1);
        let ended = Cause::Ended("exit code: 0".into());
        assert!(!steps.may_be_update(&Cause::Held("x".into())));
        assert!(steps.may_be_update(&ended));
        assert!(!steps.may_be_update(&ended));
    }

    #[test]
    fn silent_browsers_leave_time_for_every_step() {
        let limit = Duration::from_secs(20);
        let mut steps = Steps::new(true, false, 2);
        let mut left = limit;
        let mut starts = Vec::new();
        loop {
            let share = steps.share(limit, left);
            starts.push(share.as_secs());
            left -= share;
            if steps.next(&Cause::Silent).is_none() {
                break;
            }
        }
        assert_eq!(starts, [8, 4, 4, 4]);
        // The only way there is gets all of the time.
        let mut steps = Steps::new(false, true, 1);
        assert_eq!(steps.share(limit, limit), limit);
    }
}
