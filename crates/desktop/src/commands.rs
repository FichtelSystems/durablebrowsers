//! What the page asks of its window (docs/view.md).

use tauri::{AppHandle, State};

use crate::agents::Agent;
use crate::daemon::Access;
use crate::updates::{self, Update};
use crate::{App, logfile};

#[tauri::command]
pub(crate) async fn daemon(app: State<'_, App>) -> Result<Access, String> {
    // One start at a time: the page asks again when an answer takes long.
    let _one = app.asking.lock().await;
    let answer = app.daemon.access().await;
    if let Err(why) = &answer {
        logfile::line(&format!("no daemon for the page: {why}"));
    }
    answer
}

#[tauri::command]
pub(crate) async fn agents(app: State<'_, App>) -> Result<Vec<Agent>, String> {
    let agents = app.agents.clone();
    let list = tokio::task::spawn_blocking(move || agents.list());
    list.await.map_err(|e| e.to_string())?
}

#[tauri::command]
pub(crate) async fn connect(app: State<'_, App>, r#where: String) -> Result<Agent, String> {
    let agents = app.agents.clone();
    let done = tokio::task::spawn_blocking(move || agents.connect(&r#where));
    done.await.map_err(|e| e.to_string())?
}

#[tauri::command]
pub(crate) fn update(app: State<'_, App>) -> Option<Update> {
    app.updates.now()
}

#[tauri::command]
pub(crate) async fn install(app: AppHandle) -> Result<(), String> {
    updates::install(&app).await
}
