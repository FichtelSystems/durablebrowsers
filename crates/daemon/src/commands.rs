//! The short commands: start, stop, status, keys, stats, and the bridge's own start.

use std::path::{Path, PathBuf};
use std::time::Duration;

use anyhow::{Context, bail};
use hyper::Method;
use serde_json::{Value, json};
use tokio::time::{Instant, sleep, timeout};

use crate::ask::Ask;
use crate::bridge::{Bridge, KeyFile, Who, remote_of};
use crate::link::{Link, Trust};
use crate::{KeyCommand, McpArgs, lock};

/// A daemon that ends closes its browsers first, which write their logins.
const STOP: Duration = Duration::from_secs(50);

pub(crate) async fn start(data: &Path) -> anyhow::Result<()> {
    let health = Ask::starting(data).health().await?;
    println!("durablebrowsers {} runs", text(&health["version"]));
    Ok(())
}

pub(crate) async fn stop(data: &Path) -> anyhow::Result<()> {
    if !lock::is_held(data) {
        println!("no daemon runs");
        return Ok(());
    }
    let which = who_runs(data).await;
    let asked = Ask::running(data)
        .owner(Method::POST, "/owner/stop", None)
        .await;
    let until = Instant::now() + STOP;
    while lock::is_held(data) {
        // An agent at work starts the next one at once.
        if which.is_some() && who_runs(data).await.is_some_and(|now| Some(now) != which) {
            println!("stopped: an agent's call has started the next one already");
            return Ok(());
        }
        // One that ends by itself answers nothing any more.
        if let Err(e) = &asked
            && Instant::now() + STOP / 2 > until
        {
            bail!("the daemon does not take the order to stop: {e}");
        }
        if Instant::now() > until {
            bail!("the daemon has not ended within {} s", STOP.as_secs());
        }
        sleep(Duration::from_millis(100)).await;
    }
    println!("stopped: the browsers sleep and come back with the next call");
    Ok(())
}

/// The process of the daemon that answers, and when it started.
async fn who_runs(data: &Path) -> Option<(u64, u64)> {
    let ask = Ask::running(data);
    let status = ask.owner(Method::GET, "/owner/status", None);
    let now = timeout(Duration::from_secs(2), status).await.ok()?.ok()?;
    Some((now["pid"].as_u64()?, now["started"].as_u64()?))
}

pub(crate) async fn status(data: &Path, as_json: bool) -> anyhow::Result<()> {
    let now = match Ask::running(data)
        .owner(Method::GET, "/owner/status", None)
        .await
    {
        Ok(now) => now,
        Err(_) if !lock::is_held(data) => {
            if as_json {
                println!("{}", json!({"running": false}));
            } else {
                println!("no daemon runs; the next call of an agent starts it");
            }
            return Ok(());
        }
        Err(e) => return Err(e),
    };
    if as_json {
        println!("{now}");
        return Ok(());
    }
    println!(
        "durablebrowsers {} runs for {} (process {})",
        text(&now["version"]),
        since(&now["started"]),
        now["pid"]
    );
    let used = match now["used"].as_i64() {
        None | Some(0) => String::new(),
        Some(_) if now["busy"] == true => "; a call runs".to_string(),
        Some(_) => format!("; the last call was {} ago", since(&now["used"])),
    };
    println!(
        "{} browsers run, {} sleep{used}",
        now["sessions"], now["asleep"]
    );
    Ok(())
}

pub(crate) async fn key(data: &Path, command: KeyCommand) -> anyhow::Result<()> {
    let ask = Ask::starting(data);
    match command {
        KeyCommand::Create { name } => {
            let made = ask
                .owner(Method::POST, "/owner/keys", Some(&json!({"name": name})))
                .await?;
            println!("{}", text(&made["secret"]));
            eprintln!(
                "key {} \"{}\": it is shown this one time. A program sends it as `Authorization: Bearer …` to \
                 POST /mcp, or finds it in the file that DURABLEBROWSERS_KEY_FILE names.",
                text(&made["key"]["id"]),
                text(&made["key"]["name"])
            );
        }
        KeyCommand::Ls => {
            let all = ask.owner(Method::GET, "/owner/keys", None).await?;
            for key in all["keys"].as_array().into_iter().flatten() {
                let state = match (key["revoked"].as_i64(), key["ends"].as_i64()) {
                    (Some(at), _) if at != 0 => "revoked".to_string(),
                    (_, Some(at)) if at != 0 && at < store::now() => "ended".to_string(),
                    _ if key["used"] == 0 => "never used".to_string(),
                    _ => format!("used {} ago", since(&key["used"])),
                };
                println!(
                    "{:<12} {:<32} {state}",
                    text(&key["id"]),
                    text(&key["name"])
                );
            }
        }
        KeyCommand::Revoke { id } => {
            let id = page::clean(&id, 40);
            ask.owner(Method::DELETE, &format!("/owner/keys/{id}"), None)
                .await?;
            println!("{id} is revoked");
        }
    }
    Ok(())
}

pub(crate) async fn stats(data: &Path, days: u32) -> anyhow::Result<()> {
    let since = store::now() - i64::from(days) * 86_400_000;
    let path = format!("/owner/stats?since={since}");
    let all = Ask::starting(data).owner(Method::GET, &path, None).await?;
    let failures = all["failures"].as_array().cloned().unwrap_or_default();
    if failures.is_empty() {
        println!("no call failed in {days} days");
        return Ok(());
    }
    println!("calls that failed in {days} days:");
    for f in failures {
        println!(
            "{:>6}  {:<24} {}",
            f["count"],
            text(&f["tool"]),
            text(&f["kind"])
        );
    }
    Ok(())
}

/// What an MCP client starts. It never fails for want of a key or a daemon: then the agent would be without
/// its tools, and nobody there to say why.
pub(crate) async fn mcp(data: PathBuf, args: McpArgs) -> anyhow::Result<()> {
    let mut key = KeyFile::find(args.key_file);
    if args.url.is_none() {
        key.or_at(&data, &args.client);
    }
    let trust = match &args.url {
        None => Trust::Folder(data),
        Some(url) => Trust::Key {
            address: loopback(url)?,
            key: key.read(),
        },
    };
    let project = std::env::current_dir().unwrap_or_default();
    let who = Who {
        client: &args.client,
        agent: &args.agent,
        project: &project,
        remote: "",
    };
    let bridge = Bridge::new(tools::list(), Link::new(trust), key, &who);
    let link = bridge.link();
    tokio::spawn(async move {
        // Git may take its time, in WSL above all; nobody waits for it.
        let remote = remote_of(&project).await;
        link.set_header("durable-project-remote", &crate::bridge::encode(&remote));
    });
    bridge
        .run(
            tokio::io::BufReader::new(tokio::io::stdin()),
            tokio::io::stdout(),
            !args.agent.is_empty(),
        )
        .await?;
    Ok(())
}

/// `http://127.0.0.1:4330` or `localhost:4330`: the near end of a port forwarded from another computer.
fn loopback(url: &str) -> anyhow::Result<String> {
    let bare = url
        .strip_prefix("http://")
        .unwrap_or(url)
        .trim_end_matches('/');
    let bare = bare.strip_suffix("/mcp").unwrap_or(bare);
    let (name, port) = bare
        .rsplit_once(':')
        .with_context(|| format!("--url needs a port: {url}"))?;
    let port: u16 = port.parse().with_context(|| format!("--url: {url}"))?;
    match name {
        "localhost" | "127.0.0.1" => Ok(format!("127.0.0.1:{port}")),
        "[::1]" => Ok(format!("[::1]:{port}")),
        _ => bail!(
            "--url is an address of this computer, like http://127.0.0.1:{port}: forward the port over SSH"
        ),
    }
}

pub(crate) fn text(value: &Value) -> &str {
    value.as_str().unwrap_or_default()
}

pub(crate) fn since(at: &Value) -> String {
    host::ago(store::now() - at.as_i64().unwrap_or_default())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_address_of_a_forward_is_one_of_this_computer() {
        assert_eq!(loopback("http://127.0.0.1:5330").unwrap(), "127.0.0.1:5330");
        assert_eq!(
            loopback("http://localhost:5330/mcp").unwrap(),
            "127.0.0.1:5330"
        );
        assert_eq!(loopback("[::1]:5330").unwrap(), "[::1]:5330");
        for wrong in [
            "http://build-box:4330",
            "http://127.0.0.1",
            "https://a.example:1",
        ] {
            assert!(loopback(wrong).is_err(), "{wrong}");
        }
    }
}
