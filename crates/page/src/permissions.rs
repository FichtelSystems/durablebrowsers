//! Permissions. Nobody answers a prompt in a browser that an agent drives, so none may open: what is not
//! granted is denied.

use cdp::Conn;
use serde_json::json;

use crate::error::fail;
use crate::{Result, clean};

/// The names the settings know, with the browser's own.
const KNOWN: [(&str, &[&str]); 7] = [
    ("camera", &["camera"]),
    ("microphone", &["microphone"]),
    ("geolocation", &["geolocation"]),
    ("notifications", &["notifications"]),
    ("clipboard", &["clipboard-read", "clipboard-write"]),
    ("midi", &["midi"]),
    (
        "sensors",
        &[
            "accelerometer",
            "gyroscope",
            "magnetometer",
            "ambient-light-sensor",
        ],
    ),
];

/// No setting grants these: they reach out of the page.
const NEVER: [&str; 5] = [
    "display-capture",
    "window-management",
    "idle-detection",
    "nfc",
    "local-fonts",
];

/// The names a setting may hold.
pub fn permission_names() -> impl Iterator<Item = &'static str> {
    KNOWN.iter().map(|(name, _)| *name)
}

/// Grants the permissions of a browser context, the browser's own without one, and denies every other.
pub async fn set_permissions(conn: &Conn, context: Option<&str>, granted: &[String]) -> Result<()> {
    if let Some(unknown) = granted
        .iter()
        .find(|name| !permission_names().any(|known| known == name.as_str()))
    {
        let known: Vec<&str> = permission_names().collect();
        fail!(
            Argument,
            "permission {:?} is not known: it is one of {}",
            clean(unknown, 40),
            known.join(", ")
        );
    }
    let set = async |permission: &str, grant: bool| {
        let mut params = json!({
            "permission": {"name": permission},
            "setting": if grant { "granted" } else { "denied" },
        });
        if let Some(context) = context {
            params["browserContextId"] = context.into();
        }
        conn.browser().tell("Browser.setPermission", params).await
    };
    for (name, permissions) in KNOWN {
        let grant = granted.iter().any(|g| g == name);
        for permission in permissions {
            set(permission, grant).await?;
        }
    }
    for permission in NEVER {
        // An older or newer Chrome may not know one, and then has nothing to deny.
        let _ = set(permission, false).await;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::Kind;
    use cdp::fake::{Fake, Reply};

    #[tokio::test]
    async fn what_is_not_granted_is_denied() {
        let (conn, fake) = Fake::start();
        fake.on(
            "Browser.setPermission",
            |call| match call.params["permission"]["name"].as_str() {
                Some("nfc") => Reply::Error("Unknown permission type"),
                _ => json!({}).into(),
            },
        );
        set_permissions(&conn, Some("C1"), &["clipboard".into()])
            .await
            .unwrap();
        let calls = fake.calls_of("Browser.setPermission");
        let granted: Vec<&str> = calls
            .iter()
            .filter(|c| c["setting"] == "granted")
            .filter_map(|c| c["permission"]["name"].as_str())
            .collect();
        assert_eq!(granted, ["clipboard-read", "clipboard-write"]);
        assert_eq!(calls.len(), 16);
        assert!(calls.iter().all(|c| c["browserContextId"] == "C1"));

        let e = set_permissions(&conn, None, &["telepathy".into()])
            .await
            .unwrap_err();
        assert_eq!(e.kind, Kind::Argument);
    }
}
