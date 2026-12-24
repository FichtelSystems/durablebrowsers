//! Keeping house: browsers nobody uses go to sleep, old ones are replaced, and what is not needed any more is
//! deleted.

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use store::{LogKind, Settings, Size, State as Rest};
use tokio::time::MissedTickBehavior;

use crate::session::Session;
use crate::{Host, Inner};

const TICK: Duration = Duration::from_secs(5);
const DAY: i64 = 86_400_000;

/// A session without a profile sleeps this long at most, one with a profile a week.
const KEPT: i64 = DAY;
const KEPT_ON_PROFILE: i64 = 7 * DAY;
/// A deleted profile can be brought back by hand for this long.
const TRASH: i64 = 7 * DAY;
/// A shared browser without sessions is kept ready for this long after the last.
const READY: i64 = 30 * 60_000;

/// The folders of the shared browsers of the daemon before this one.
pub(crate) fn left_in_pool(data: &Path) -> Vec<PathBuf> {
    let pool = std::fs::read_dir(data.join("pool")).into_iter();
    pool.flatten().flatten().map(|e| e.path()).collect()
}

/// Does it as long as the host is there. `left` is what the daemon before it had in the pool.
pub(crate) fn keep(host: &Host, left: Vec<PathBuf>) {
    let weak = Arc::downgrade(&host.0);
    tokio::spawn(async move {
        let upgrade = |weak: &std::sync::Weak<Inner>| weak.upgrade().map(Host);
        if let Some(host) = upgrade(&weak) {
            host.sweep(left).await;
        }
        let mut ticks = tokio::time::interval(TICK);
        ticks.set_missed_tick_behavior(MissedTickBehavior::Delay);
        let mut settings = None;
        for n in 0u64.. {
            ticks.tick().await;
            let Some(host) = upgrade(&weak) else { return };
            if host.is_ending() {
                return;
            }
            host.reload(&mut settings);
            host.no_future();
            host.renew_kept().await;
            host.rest_idle().await;
            if n % 2 == 0 {
                host.memory().await;
            }
            if n % 12 == 0 {
                host.replace_old().await;
                host.forget_old().await;
            }
            if n % 120 == 0 {
                host.disk().await;
            }
        }
    });
}

impl Host {
    /// What a daemon that was killed left: shared browsers' folders, and processes on profiles.
    async fn sweep(&self, left: Vec<PathBuf>) {
        let data = self.0.data.clone();
        let swept = tokio::task::spawn_blocking(move || {
            let profiles = std::fs::read_dir(data.join("profiles"));
            let profiles = profiles.into_iter().flatten().flatten();
            for folder in left.iter().cloned().chain(profiles.map(|e| e.path())) {
                if let Err(e) = chrome::folder::end_holders(&data, &folder) {
                    tracing::warn!("a leftover browser was not ended: {e}");
                }
            }
            left
        });
        for folder in swept.await.unwrap_or_default() {
            tokio::spawn(async move { crate::chromes::remove(&folder).await });
        }
    }

    /// The computer's clock may have been set back. A time that lies ahead would never be long ago.
    fn no_future(&self) {
        let now = store::now();
        for session in self.all() {
            let mut state = session.state();
            state.row.used = state.row.used.min(now);
            if let Some((_, at)) = &mut state.spare {
                *at = now.min(*at);
            }
        }
    }

    /// Reads the browsers on profiles that nobody uses from time to time: a page renews its login by itself,
    /// and after a crash an old copy would go over what Chrome has written.
    async fn renew_kept(&self) {
        let before = store::now() - self.0.times.renew.as_millis() as i64;
        let due = self.all().into_iter().filter(|session| {
            let state = session.state();
            let old = state.spare.as_ref().is_none_or(|(_, at)| *at < before);
            state.runtime.is_some() && state.row.profile.is_some() && old
        });
        let reads = due.map(async |session| {
            // Never beside a call, which is followed by a read of its own.
            let idle = session.try_turn().is_some();
            if idle && let Some(runtime) = session.runtime() {
                self.spare(&session, &runtime).await;
            }
        });
        futures::future::join_all(reads).await;
    }

    fn reload(&self, seen: &mut Option<store::Loaded>) {
        if seen.as_ref().is_some_and(|s| !s.changed()) {
            return;
        }
        let loaded = Settings::load(&self.0.data);
        let first = seen.is_none();
        let settings = loaded.settings.clone();
        for problem in &loaded.problems {
            tracing::warn!("{problem}");
            self.0
                .store
                .log(LogKind::House, "", "", &problem.to_string());
        }
        *seen = Some(loaded);
        if first || *self.0.settings.read() == settings {
            return;
        }
        self.0.room.resize(settings.max_live);
        *self.0.settings.write() = settings;
        let host = self.clone();
        tokio::spawn(async move {
            let mut chromes = host.shared().await;
            for runtime in host.runtimes() {
                if !chromes.iter().any(|c| Arc::ptr_eq(c, &runtime.chrome)) {
                    chromes.push(runtime.chrome.clone());
                }
            }
            for chrome in chromes {
                if let Err(e) = chrome.guard.set(host.rules()).await {
                    tracing::warn!("a browser did not take the new rules: {e}");
                }
            }
        });
    }

    pub(crate) fn all(&self) -> Vec<Arc<Session>> {
        self.0.sessions.lock().values().cloned().collect()
    }

    fn runtimes(&self) -> Vec<Arc<crate::runtime::Runtime>> {
        self.all().iter().filter_map(|s| s.runtime()).collect()
    }

    async fn rest_idle(&self) {
        let idle = self.0.settings.read().idle.as_millis() as i64;
        for session in self.all() {
            if session.runtime().is_some() && session.state().row.used + idle < store::now() {
                self.rest(&session, "nobody used it").await;
            }
        }
    }

    /// Puts the browser to sleep that was idle the longest, while all of them take more than they may.
    async fn memory(&self) {
        if self.runtimes().is_empty() {
            return;
        }
        let data = self.0.data.clone();
        let used = tokio::task::spawn_blocking(move || {
            let all = chrome::process::list(&data).unwrap_or_default();
            all.iter().map(|p| p.private).sum::<u64>()
        });
        let most = match self.0.settings.read().memory {
            Size::Bytes(bytes) => bytes,
            Size::Percent(percent) => chrome::process::total_memory() / 100 * u64::from(percent),
        };
        let used = used.await.unwrap_or(0);
        if most > 0
            && used > most
            && let Some(session) = self.idle_longest(false)
        {
            let mib = |bytes: u64| bytes >> 20;
            let why = format!("the browsers took {} of {} MB", mib(used), mib(most));
            self.rest(&session, &why).await;
        }
    }

    /// A browser that ran for long, or that is older than the installed one, is replaced while nobody uses it.
    async fn replace_old(&self) {
        let chosen = self.0.settings.read().chrome.clone();
        let installed = tokio::task::spawn_blocking(move || chrome::find(chosen.as_deref()));
        let installed: HashMap<PathBuf, String> = installed
            .await
            .unwrap_or_default()
            .into_iter()
            // One that waits to be swapped in would start as the old one again.
            .filter(|i| !i.pending)
            .filter_map(|i| Some((i.path, i.version?)))
            .collect();
        let age = self.0.settings.read().recycle_after.as_millis() as i64;
        let old = |c: &crate::chromes::Chrome| {
            let newer = installed.get(c.browser.program());
            c.started + age < store::now()
                || newer.is_some_and(|new| chrome::newer(new, c.browser.version()))
        };
        self.retire_shared(old, store::now() - READY).await;
        let fresh = store::now() - self.0.times.fresh.as_millis() as i64;
        for session in self.all() {
            let is_old = session.runtime().is_some_and(|r| old(&r.chrome));
            let quiet = session.state().row.used < fresh;
            if is_old && quiet {
                self.rest(&session, "its browser was old").await;
            }
        }
    }

    async fn forget_old(&self) {
        if let Err(e) = self.try_forget_old().await {
            tracing::warn!("old sessions were not deleted: {e}");
        }
    }

    async fn try_forget_old(&self) -> store::Result<()> {
        let store = &self.0.store;
        let now = store::now();
        for session in self.all() {
            let (asleep, keep, used, on_profile) = {
                let row = &session.state().row;
                let asleep = row.state == Rest::Asleep;
                (asleep, row.keep, row.used, row.profile.is_some())
            };
            let most = if on_profile { KEPT_ON_PROFILE } else { KEPT };
            if asleep
                && !keep
                && used + most < now
                && let Some(_turn) = session.try_turn()
                && let Err(e) = self.end(&session, "nobody used it any more").await
            {
                tracing::warn!(session = session.id, "{e}");
            }
        }
        let history = self.0.settings.read().keep_history.as_millis() as i64;
        for old in store.closed_before(now - history)? {
            let files = store.delete_session(&old.id)?;
            self.delete(files);
            let folder = self.0.data.join("pictures").join(&old.id);
            tokio::spawn(async move { crate::chromes::remove(&folder).await });
        }
        for profile in store.profiles_deleted_before(now - TRASH)? {
            let folder = self.0.data.join("profiles").join(&profile.id);
            crate::chromes::remove(&folder).await;
            if !folder.exists() {
                store.purge_profile(&profile.id)?;
            }
        }
        store.trim_log(now - history)?;
        Ok(())
    }

    /// Removes files of the data folder, by the names the store gave.
    pub(crate) fn delete(&self, files: Vec<String>) {
        let data = self.0.data.clone();
        tokio::task::spawn_blocking(move || {
            for file in files {
                let _ = std::fs::remove_file(data.join(file));
            }
        });
    }
}
