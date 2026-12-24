//! The window: the page of this program and nothing else. It exists only while it is open, so that no WebView
//! runs for a tray alone.

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use tauri::webview::{Color, NewWindowResponse, PageLoadEvent};
use tauri::{
    AppHandle, LogicalSize, Manager, Theme, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder,
    WindowEvent, Wry,
};
use tauri_plugin_window_state::{AppHandleExt, StateFlags};

use crate::{App, logfile};

pub(crate) const MAIN: &str = "main";
const SIZE: LogicalSize<f64> = LogicalSize::new(1280.0, 840.0);
const LEAST: LogicalSize<f64> = LogicalSize::new(560.0, 420.0);
/// A page that has not loaded by then is shown as it is.
const LOADED: Duration = Duration::from_secs(3);

/// Chromium asks the person before a page from elsewhere may reach a port of this computer, and the daemon is
/// on one. WebView2 159 does not count this page among them, but the runtime updates itself, and the page may
/// load nothing but itself: so the question is switched off. The first three are wry's own.
const SWITCHES: &str = "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection,\
    LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSockets,\
    LocalNetworkAccessChecksSplitPermissions";

/// The browser's own menu offers to print, save and reload the page.
const NO_MENU: &str = "addEventListener('contextmenu', (event) => event.preventDefault(), true);";

/// What is remembered of the window.
pub(crate) fn remembered() -> StateFlags {
    StateFlags::SIZE | StateFlags::POSITION | StateFlags::MAXIMIZED
}

pub(crate) fn is_open(app: &AppHandle) -> bool {
    app.get_webview_window(MAIN).is_some()
}

/// Opens the window, or brings it to the front.
pub(crate) fn show(app: &AppHandle) {
    let app = app.clone();
    // Not where it was asked for: a window that is built in an event of another waits for itself on Windows.
    tauri::async_runtime::spawn(async move {
        if let Some(window) = app.get_webview_window(MAIN) {
            bring_forward(&window);
            return;
        }
        let building = &app.state::<App>().building;
        if building.swap(true, Ordering::SeqCst) {
            return;
        }
        if let Err(e) = build(&app) {
            logfile::line(&format!("the window does not open: {e}"));
        }
        building.store(false, Ordering::SeqCst);
    });
}

/// A build for trying things takes others: WebView2 does not read its own variable beside these.
fn switches() -> String {
    let given = std::env::var("DURABLEBROWSERS_WEBVIEW").ok();
    let given = given.filter(|_| cfg!(debug_assertions));
    given.unwrap_or_else(|| SWITCHES.to_owned())
}

fn build(app: &AppHandle) -> tauri::Result<()> {
    let shown = Arc::new(AtomicBool::new(false));
    let loaded = shown.clone();
    let window = WebviewWindowBuilder::<Wry, _>::new(app, MAIN, WebviewUrl::default())
        .title("durablebrowsers")
        .inner_size(SIZE.width, SIZE.height)
        .min_inner_size(LEAST.width, LEAST.height)
        .theme(None)
        .visible(false)
        .additional_browser_args(&switches())
        .browser_accelerator_keys(cfg!(debug_assertions))
        .general_autofill_enabled(false)
        .initialization_script(NO_MENU)
        .on_navigation(is_own)
        .on_new_window(|_, _| NewWindowResponse::Deny)
        .on_page_load(move |window, load| {
            if load.event() == PageLoadEvent::Finished && !loaded.swap(true, Ordering::SeqCst) {
                bring_forward(&window);
            }
        })
        .build()?;
    let _ = window.set_background_color(Some(ground(window.theme().unwrap_or(Theme::Light))));
    let _ = fit(&window);
    let app = app.clone();
    window.on_window_event(move |event| {
        if let WindowEvent::CloseRequested { .. } = event {
            remember(&app);
        }
    });
    tauri::async_runtime::spawn(async move {
        tokio::time::sleep(LOADED).await;
        if !shown.swap(true, Ordering::SeqCst) {
            bring_forward(&window);
        }
    });
    Ok(())
}

/// Writes down where the window is: the process may be ended before it does so itself.
pub(crate) fn remember(app: &AppHandle) {
    if let Err(e) = app.save_window_state(remembered()) {
        logfile::line(&format!("the window's place is not remembered: {e}"));
    }
}

/// The ground of the page (`web/index.html`), before there is a page.
fn ground(theme: Theme) -> Color {
    match theme {
        Theme::Dark => Color(0x13, 0x13, 0x13, 0xff),
        _ => Color(0xf2, 0xf2, 0xf3, 0xff),
    }
}

/// A window larger than the screen it opens on becomes smaller: the screen may be another than last time.
fn fit(window: &WebviewWindow) -> tauri::Result<()> {
    let Some(screen) = window.current_monitor()? else {
        return Ok(());
    };
    let room = screen.work_area().size;
    let (outer, inner) = (window.outer_size()?, window.inner_size()?);
    if window.is_maximized()? || (outer.width <= room.width && outer.height <= room.height) {
        return Ok(());
    }
    let frame = (outer.width - inner.width, outer.height - inner.height);
    window.set_size(tauri::PhysicalSize::new(
        inner.width.min(room.width.saturating_sub(frame.0)),
        inner.height.min(room.height.saturating_sub(frame.1)),
    ))?;
    window.set_position(screen.work_area().position)
}

fn bring_forward(window: &WebviewWindow) {
    let _ = window.unminimize();
    let _ = window.show();
    let _ = window.set_focus();
}

/// Only the page inside this program loads. Tauri serves it without a port: one on the same name is another
/// program's.
fn is_own(url: &Url) -> bool {
    let host = match url.scheme() {
        "tauri" => "localhost",
        "http" => "tauri.localhost",
        _ => return url.as_str() == "about:blank",
    };
    url.host_str() == Some(host) && url.port().is_none()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn nothing_but_the_page_loads_in_the_window() {
        let own = |url: &str| is_own(&Url::parse(url).unwrap());
        assert!(own("http://tauri.localhost/index.html#/history"));
        assert!(own("tauri://localhost/") && own("about:blank"));
        for other in [
            "https://tauri.localhost/",
            "http://tauri.localhost:4330/",
            "http://127.0.0.1:4330/",
            "http://localhost/",
            "https://example.com/",
            "tauri://example.com/",
            "javascript:alert(1)",
            "data:text/html,hi",
            "file:///C:/Windows/",
        ] {
            assert!(!own(other), "{other}");
        }
    }
}
