//! The program updates itself from the public releases, only when the build had the public half of the key
//! that signs them; without it there is no look and no entry. What was downloaded is checked against its
//! signature, which must name the version, before anything runs it. The installer then does the work
//! (`setup`), and brings the old programs back when the new daemon does not answer.

pub(crate) mod decide;
#[cfg(test)]
mod tests;

use std::path::PathBuf;
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde::Serialize;
use tauri::plugin::TauriPlugin;
use tauri::{AppHandle, Context, Emitter, Manager, Runtime, Url, Wry};
use tauri_plugin_updater::{Config, Updater, UpdaterExt};

use crate::{App, child, logfile, tray, window};
use decide::{Failed, Mode, Rounds, nobody_works};

const LATEST: &str =
    "https://github.com/FichtelSystems/durablebrowsers/releases/latest/download/latest.json";
/// How often it looks whether an update that waits disturbs nobody now.
const TURN: Duration = Duration::from_secs(30);

/// An update as the page is told of it.
#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub(crate) struct Update {
    pub(crate) version: String,
    pub(crate) state: State,
    pub(crate) said: String,
}

#[derive(Clone, Copy, Debug, Serialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub(crate) enum State {
    Found,
    Loading,
    Ready,
    Failed,
}

#[derive(Default)]
pub(crate) struct Updates {
    told: Mutex<Option<Update>>,
    waiting: Mutex<Option<Waiting>>,
    /// One look or one installation at a time.
    busy: tokio::sync::Mutex<()>,
}

/// An installer that was downloaded and checked.
#[derive(Clone)]
struct Waiting {
    update: tauri_plugin_updater::Update,
    file: PathBuf,
}

impl Updates {
    pub(crate) fn now(&self) -> Option<Update> {
        lock(&self.told).clone()
    }
}

fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex.lock().unwrap_or_else(PoisonError::into_inner)
}

pub(crate) fn public_key() -> Option<&'static str> {
    // Elsewhere the package manager updates.
    option_env!("DURABLEBROWSERS_UPDATE_KEY").filter(|_| cfg!(windows))
}

/// Given at run time, so that `tauri.conf.json` names no key.
pub(crate) fn configure<R: Runtime>(context: &mut Context<R>, key: &str) {
    context.config_mut().plugins.0.insert(
        "updater".into(),
        serde_json::json!({ "pubkey": key, "requireSignedVersion": true }),
    );
}

pub(crate) fn plugin() -> TauriPlugin<Wry, Config> {
    tauri_plugin_updater::Builder::new().build()
}

/// Looks and installs for as long as the program runs; not without the key.
pub(crate) fn start(app: &AppHandle) {
    let folder = folder(app);
    let _ = std::fs::remove_dir_all(&folder);
    if public_key().is_none() {
        return;
    }
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let started = Instant::now();
        let mut rounds = Rounds::new();
        let data = app.state::<App>().daemon.data.clone();
        if let Some(failed) = failed(&app) {
            tell(&app, Some((failed.version, State::Failed, failed.why)));
        }
        loop {
            tokio::time::sleep(TURN).await;
            let mode = Mode::read(&data);
            if rounds.due(started.elapsed(), mode) {
                look(&app).await;
            }
            let ready = app.state::<App>().updates.now();
            if mode == Mode::Auto && ready.is_some_and(|update| update.state == State::Ready) {
                let status = app.state::<App>().daemon.clone().status().await;
                if nobody_works(&status, now())
                    && let Err(why) = install(&app).await
                {
                    logfile::line(&format!("update: {why}"));
                }
            }
        }
    });
}

fn now() -> u64 {
    let since = SystemTime::now().duration_since(UNIX_EPOCH);
    since.map_or(0, |since| since.as_millis() as u64)
}

/// The version that did not work, unless a newer one runs by now.
fn failed(app: &AppHandle) -> Option<Failed> {
    let data = &app.state::<App>().daemon.data;
    let failed = Failed::read(data)?;
    let newer = semver::Version::parse(&failed.version)
        .is_ok_and(|version| version > app.package_info().version);
    if !newer {
        Failed::forget(data);
    }
    newer.then_some(failed)
}

fn tell(app: &AppHandle, update: Option<(String, State, String)>) {
    let update = update.map(|(version, state, said)| Update {
        version,
        state,
        said,
    });
    let updates = &app.state::<App>().updates;
    {
        let mut told = lock(&updates.told);
        if *told == update {
            return;
        }
        if let Some(update) = &update {
            let said = format!(
                "update {} {:?} {}",
                update.version, update.state, update.said
            );
            logfile::line(said.trim_end());
        }
        told.clone_from(&update);
    }
    tray::offer(app, lock(&updates.waiting).is_some());
    let _ = app.emit("update", update);
}

/// Looks for a newer version and downloads it. What waits already stays when nothing better comes.
async fn look(app: &AppHandle) {
    let state = app.state::<App>();
    let _one = state.updates.busy.lock().await;
    let found = match updater(app, LATEST) {
        Ok(updater) => updater.check().await.map_err(words),
        Err(why) => Err(why),
    };
    let update = match found {
        Ok(Some(update)) => update,
        Ok(None) => return,
        Err(why) => return logfile::line(&format!("no look for updates: {why}")),
    };
    let version = update.version.clone();
    let has = lock(&state.updates.waiting)
        .as_ref()
        .is_some_and(|waiting| waiting.update.version == version);
    if has {
        return;
    }
    let tell = |state, said: &str| tell(app, Some((version.clone(), state, said.to_owned())));
    tell(State::Found, "");
    tell(State::Loading, "");
    match load(app, &update).await {
        Ok(file) => {
            *lock(&state.updates.waiting) = Some(Waiting { update, file });
            match failed(app).filter(|failed| failed.version == version) {
                Some(failed) => tell(State::Failed, &failed.why),
                None => tell(State::Ready, ""),
            }
        }
        Err(why) => tell(State::Failed, &why),
    }
}

fn updater<R: Runtime>(app: &impl Manager<R>, latest: &str) -> Result<Updater, String> {
    let latest = Url::parse(latest).map_err(|e| e.to_string())?;
    app.app_handle()
        .updater_builder()
        .timeout(Duration::from_secs(10 * 60))
        .endpoints(vec![latest])
        .and_then(|builder| builder.build())
        .map_err(words)
}

/// What went wrong, without the address: the one a release is stored at is signed for whoever has it.
fn words(e: tauri_plugin_updater::Error) -> String {
    match e {
        tauri_plugin_updater::Error::Reqwest(e) => e.without_url().to_string(),
        other => other.to_string(),
    }
}

/// Of the window's own folder, which goes with the program.
fn folder(app: &AppHandle) -> PathBuf {
    let local = app.path().app_local_data_dir();
    local
        .unwrap_or_else(|_| std::env::temp_dir())
        .join("update")
}

/// Kept as a file, not in the memory of a program that waits for days.
async fn load(app: &AppHandle, update: &tauri_plugin_updater::Update) -> Result<PathBuf, String> {
    let bytes = update.download(|_, _| {}, || {}).await.map_err(words)?;
    let folder = folder(app);
    let file = folder.join(format!("durablebrowsers-setup-{}.exe", update.version));
    std::fs::create_dir_all(&folder)
        .and_then(|()| std::fs::write(&file, bytes))
        .map_err(|e| format!("The download could not be kept: {e}"))?;
    Ok(file)
}

pub(crate) fn install_from_tray(app: &AppHandle) {
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        if let Err(why) = install(&app).await {
            logfile::line(&format!("update: {why}"));
        }
    });
}

/// Runs the installer of the update that waits. It ends this program when it is ready to replace it, so
/// that a failure before that leaves everything as it is.
pub(crate) async fn install(app: &AppHandle) -> Result<(), String> {
    let state = app.state::<App>();
    let _one = state.updates.busy.lock().await;
    let Some(Waiting { update, file }) = lock(&state.updates.waiting).clone() else {
        return Err("No update waits".to_owned());
    };
    let version = update.version.clone();
    let failed = |why: String| {
        *lock(&state.updates.waiting) = None;
        tell(app, Some((version.clone(), State::Failed, why.clone())));
        why
    };
    // Checked again: the file lay on the disk.
    let bytes = std::fs::read(&file).map_err(|e| failed(format!("The download is gone: {e}")))?;
    update.verify(&bytes).map_err(|e| failed(words(e)))?;
    drop(bytes);
    window::remember(app);
    let mut args = vec!["/S", "/UPDATE"];
    if window::is_open(app) {
        args.push("/OPEN");
    }
    logfile::line(&format!("update {version}: the installer starts"));
    let mut installer = child::begin(&file, &args)
        .map_err(|e| failed(format!("The installer did not start: {e}")))?;
    let ended = tokio::task::spawn_blocking(move || installer.wait()).await;
    // Only an installer that changed nothing leaves this program alive to say so.
    let how = match ended {
        Ok(Ok(status)) => status.to_string(),
        Ok(Err(e)) => e.to_string(),
        Err(e) => e.to_string(),
    };
    Err(failed(format!(
        "The installer stopped before it changed anything ({how})"
    )))
}
