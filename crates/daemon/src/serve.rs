//! The daemon: one data folder, one port of loopback, all the browsers.

use std::io;
use std::net::{Ipv4Addr, SocketAddr};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use anyhow::{Context, bail};
use host::{Config, Host};
use store::{Settings, Store};
use tokio::net::TcpListener;
use tokio::sync::Notify;
use tokio::time::timeout;
use tools::Tools;

use crate::guard::Guard;
use crate::mcp::Mcp;
use crate::proof::Owner;
use crate::routes::{Daemon, router};
use crate::{folder, lock};

/// How long the browsers have to write their cookies and end.
const REST: Duration = Duration::from_secs(40);
/// How long answers under way may take after that.
const ANSWERS: Duration = Duration::from_secs(2);

pub(crate) struct Options {
    pub(crate) data: PathBuf,
    /// The port it takes when that is free, instead of the one of the settings. Where it really is stands
    /// in `daemon.addr`.
    pub(crate) port: Option<u16>,
    pub(crate) dev_origin: Option<String>,
    pub(crate) chrome_args: Vec<String>,
}

/// Serves until it is told to end.
pub(crate) async fn serve(options: Options) -> anyhow::Result<()> {
    let data = &options.data;
    folder::own(data).with_context(|| format!("the data folder {}", data.display()))?;
    let Some(_lock) = lock::take_soon(data).await.context("daemon.lock")? else {
        bail!("another durablebrowsers serves {} already", data.display());
    };
    // With the lock no other one has it: what stands there is of a daemon that is gone.
    let _ = std::fs::remove_file(data.join("daemon.addr"));
    let store = Arc::new(Store::open(data)?);
    let taking = store.clone();
    let taken = tokio::task::spawn_blocking(move || taking.import()).await??;
    if let Some(taken) = taken {
        tracing::info!("{taken}");
    }
    let owner = Owner::read_or_make(data).context("owner.token")?;
    let settings = Settings::load(data).settings;
    let listener = listen(options.port.unwrap_or(settings.port))
        .await
        .context("no port of this computer")?;
    let address = listener.local_addr()?;
    let host = Host::new(Config {
        data: data.clone(),
        store: store.clone(),
        settings,
        chrome_args: options.chrome_args,
        daemon: address,
        times: host::Times::default(),
    })?;
    let stop = Arc::new(Notify::new());
    let daemon = Daemon {
        guard: Arc::new(Guard::new(owner, store.clone(), options.dev_origin)),
        tools: Tools::new(host.clone()),
        mcp: Arc::new(Mcp::new(tools::list())),
        address: address.to_string().into(),
        stop: stop.clone(),
        started: store::now(),
    };
    let ending = host.clone();
    let server = axum::serve(listener, router(daemon))
        .with_graceful_shutdown(async move { ending.ending().await });
    let mut server = tokio::spawn(server.into_future());
    say_where(data, address).context("daemon.addr")?;
    tracing::info!(
        "durablebrowsers {} serves {} on {address}",
        env!("CARGO_PKG_VERSION"),
        data.display()
    );
    tokio::select! {
        () = stop.notified() => tracing::info!("asked to end"),
        () = system_ends() => tracing::info!("the system asks to end"),
        broke = &mut server => tracing::error!("the server ended: {broke:?}"),
    }
    let _ = std::fs::remove_file(data.join("daemon.addr"));
    if timeout(REST, host.stop()).await.is_err() {
        tracing::warn!("a browser did not end in time and is ended with the daemon");
    }
    let _ = timeout(ANSWERS, server).await;
    let _ = tokio::task::spawn_blocking(move || store.flush()).await;
    tracing::info!("ended");
    Ok(())
}

/// The port that was asked for, or any that is free.
async fn listen(port: u16) -> io::Result<TcpListener> {
    match TcpListener::bind((Ipv4Addr::LOCALHOST, port)).await {
        Ok(listener) => Ok(listener),
        Err(e) => {
            tracing::warn!("port {port} is not free ({e}): another one is used");
            TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).await
        }
    }
}

/// Tells everybody who looks for the daemon where it is.
fn say_where(data: &Path, address: SocketAddr) -> io::Result<()> {
    let new = data.join("daemon.addr.new");
    std::fs::write(&new, address.to_string())?;
    std::fs::rename(new, data.join("daemon.addr"))
}

#[cfg(unix)]
async fn system_ends() {
    use tokio::signal::unix::{SignalKind, signal};
    let (Ok(mut term), Ok(mut int)) = (
        signal(SignalKind::terminate()),
        signal(SignalKind::interrupt()),
    ) else {
        return std::future::pending().await;
    };
    tokio::select! {
        _ = term.recv() => {}
        _ = int.recv() => {}
    }
}

#[cfg(windows)]
async fn system_ends() {
    use tokio::signal::windows::{ctrl_break, ctrl_c, ctrl_close, ctrl_logoff, ctrl_shutdown};
    let (Ok(mut c), Ok(mut brk), Ok(mut close), Ok(mut logoff), Ok(mut shutdown)) = (
        ctrl_c(),
        ctrl_break(),
        ctrl_close(),
        ctrl_logoff(),
        ctrl_shutdown(),
    ) else {
        return std::future::pending().await;
    };
    tokio::select! {
        _ = c.recv() => {}
        _ = brk.recv() => {}
        _ = close.recv() => {}
        _ = logoff.recv() => {}
        _ = shutdown.recv() => {}
    }
}
