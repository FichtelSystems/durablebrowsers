//! durablebrowsers' window and tray. The browsers are the daemon's (`durablebrowsers.exe`, beside this
//! program), which outlives it. The installer runs this program too, for its steps (`setup`).

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod agents;
mod child;
mod commands;
mod daemon;
mod http;
mod logfile;
mod names;
mod setup;
mod sys;
mod tray;
mod updates;
mod window;

use std::path::PathBuf;
use std::process::ExitCode;
use std::sync::Arc;
use std::sync::atomic::AtomicBool;

use tauri::{AppHandle, Manager, RunEvent};

use agents::{Agents, Program};
use daemon::Daemon;
use names::Names;
use updates::Updates;

/// Started at logon: only the tray.
const HIDDEN: &str = "--hidden";

/// What the program works with.
pub(crate) struct App {
    daemon: Daemon,
    agents: Arc<dyn Agents>,
    updates: Updates,
    /// Held while the page is told where the daemon is.
    asking: tokio::sync::Mutex<()>,
    /// The window is being built.
    building: AtomicBool,
}

fn main() -> ExitCode {
    sys::keep_own_output();
    let args: Vec<String> = std::env::args().skip(1).collect();
    if args.first().is_some_and(|arg| arg == "--setup") {
        // The installer reads both alike.
        let (said, code) = match setup::main(&args[1..]) {
            Ok(said) => (said, ExitCode::SUCCESS),
            Err(why) => (why, ExitCode::FAILURE),
        };
        use std::io::Write;
        let _ = write!(std::io::stdout(), "{said}");
        return code;
    }
    run(&args)
}

fn run(args: &[String]) -> ExitCode {
    let names = Names::of_this_build();
    let given = args.iter().position(|arg| arg == "--data");
    let data = given.and_then(|at| args.get(at + 1)).map(PathBuf::from);
    let data = data.unwrap_or_else(|| names.data());
    logfile::start(&data);
    let hidden = args.iter().any(|arg| arg == HIDDEN);
    let agents = Program {
        path: daemon_program(),
        data: data.clone(),
    };
    let state = App {
        daemon: Daemon::new(data, daemon_program()),
        agents: Arc::new(agents),
        updates: Updates::default(),
        asking: tokio::sync::Mutex::default(),
        building: AtomicBool::new(false),
    };
    let mut context = tauri::generate_context!();
    let mut builder = tauri::Builder::default();
    if let Some(key) = updates::public_key() {
        updates::configure(&mut context, key);
        builder = builder.plugin(updates::plugin());
    }
    let app = builder
        .plugin(tauri_plugin_single_instance::init(|app, args, _folder| {
            if !args.iter().any(|arg| arg == HIDDEN) {
                window::show(app);
            }
        }))
        .plugin(
            tauri_plugin_window_state::Builder::new()
                .with_state_flags(window::remembered())
                .build(),
        )
        .manage(state)
        .invoke_handler(tauri::generate_handler![
            commands::daemon,
            commands::agents,
            commands::connect,
            commands::update,
            commands::install,
        ])
        .setup(move |app| {
            begin(app.handle(), hidden);
            Ok(())
        })
        .build(context);
    let app = match app {
        Ok(app) => app,
        Err(e) => {
            logfile::line(&format!("the program does not start: {e}"));
            return ExitCode::FAILURE;
        }
    };
    app.run(|_, event| {
        // The last window closed: the tray stays. `exit` has a code.
        if let RunEvent::ExitRequested {
            api, code: None, ..
        } = event
        {
            api.prevent_exit();
        }
    });
    ExitCode::SUCCESS
}

fn begin(app: &AppHandle, hidden: bool) {
    let version = &app.package_info().version;
    logfile::line(&format!("durablebrowsers {version}: the tray starts"));
    if let Err(e) = tray::build(app) {
        logfile::line(&format!("no mark in the notification area: {e}"));
    }
    if hidden {
        // Programs that reach the daemon by its address start none themselves.
        let daemon = app.state::<App>().daemon.clone();
        tauri::async_runtime::spawn(async move {
            if let Err(why) = daemon.ensure().await {
                logfile::line(&format!("no daemon at the start: {why}"));
            }
        });
    } else {
        window::show(app);
    }
    updates::start(app);
    let programs = std::env::current_exe().ok();
    if let Some(programs) = programs.as_deref().and_then(|program| program.parent()) {
        // During an installation they are what it goes back to.
        if setup::files::Journal::read(programs).is_none() {
            setup::files::clear_leftovers(programs);
        }
    }
}

/// `durablebrowsers.exe` beside this program, or the one a developer names.
fn daemon_program() -> PathBuf {
    if let Some(named) = std::env::var_os("DURABLEBROWSERS_EXE") {
        return named.into();
    }
    let this = std::env::current_exe().unwrap_or_default();
    let name = if cfg!(windows) {
        names::DAEMON
    } else {
        "durablebrowsers"
    };
    this.with_file_name(name)
}
