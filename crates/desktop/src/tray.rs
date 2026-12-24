//! The mark in the notification area: it opens the window, and it is all there is while the window is closed.

use tauri::image::Image;
use tauri::menu::{Menu, MenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, Wry, include_image};

use crate::daemon::Status;
use crate::{App, updates, window};

const ID: &str = "main";
const OPEN: &str = "open";
const UPDATE: &str = "update";
const QUIT: &str = "quit";

pub(crate) fn build(app: &AppHandle) -> tauri::Result<()> {
    TrayIconBuilder::with_id(ID)
        .icon(icon(app))
        .tooltip("durablebrowsers")
        .menu(&menu(app, false)?)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            OPEN => window::show(app),
            UPDATE => updates::install_from_tray(app),
            QUIT => {
                window::remember(app);
                app.exit(0);
            }
            _ => {}
        })
        .on_tray_icon_event(|tray, event| match event {
            TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } => window::show(tray.app_handle()),
            TrayIconEvent::Enter { .. } => say(tray),
            _ => {}
        })
        .build(app)?;
    Ok(())
}

fn menu(app: &AppHandle, update: bool) -> tauri::Result<Menu<Wry>> {
    let item = |id, text| MenuItem::with_id(app, id, text, true, None::<&str>);
    let menu = Menu::with_items(app, &[&item(OPEN, "Open")?])?;
    if update {
        menu.append(&item(UPDATE, "Restart and update")?)?;
    }
    menu.append(&item(QUIT, "Quit")?)?;
    Ok(menu)
}

/// Offers the update that waits, or takes the offer back.
pub(crate) fn offer(app: &AppHandle, update: bool) {
    if let (Some(tray), Ok(menu)) = (app.tray_by_id(ID), menu(app, update)) {
        let _ = tray.set_menu(Some(menu));
    }
}

/// The daemon is asked when somebody points at the mark, and not before.
fn say(tray: &TrayIcon) {
    let tray = tray.clone();
    tauri::async_runtime::spawn(async move {
        let daemon = tray.app_handle().state::<App>().daemon.clone();
        let _ = tray.set_tooltip(Some(tip(&daemon.status().await)));
    });
}

fn tip(status: &Result<Option<Status>, String>) -> String {
    let now = match status {
        Ok(Some(Status { sessions: 0, .. })) => "no browser is open",
        Ok(Some(Status { sessions: 1, .. })) => "1 browser is open",
        Ok(Some(status)) => {
            return format!("durablebrowsers: {} browsers are open", status.sessions);
        }
        Ok(None) => "starts when an agent needs it",
        Err(_) => "does not answer",
    };
    format!("durablebrowsers: {now}")
}

/// The picture drawn for the size the taskbar has at this scale: a scaled one is blurred.
fn icon(app: &AppHandle) -> Image<'static> {
    let screen = app.primary_monitor().ok().flatten();
    let scale = screen.map_or(1.0, |screen| screen.scale_factor());
    match (16.0 * scale).round() as u32 {
        ..=16 => include_image!("icons/tray/16.png"),
        17..=20 => include_image!("icons/tray/20.png"),
        21..=24 => include_image!("icons/tray/24.png"),
        25..=32 => include_image!("icons/tray/32.png"),
        33..=40 => include_image!("icons/tray/40.png"),
        _ => include_image!("icons/tray/48.png"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_mark_says_whether_browsers_run() {
        let open = |sessions| {
            Ok(Some(Status {
                sessions,
                ..Status::default()
            }))
        };
        assert_eq!(tip(&open(0)), "durablebrowsers: no browser is open");
        assert_eq!(tip(&open(1)), "durablebrowsers: 1 browser is open");
        assert_eq!(tip(&open(7)), "durablebrowsers: 7 browsers are open");
        assert!(tip(&Ok(None)).ends_with("starts when an agent needs it"));
    }
}
