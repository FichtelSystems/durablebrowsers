//! Why a request failed, in a few words.

use serde::Deserialize;

/// How Chrome tells that a request failed.
#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(super) struct Failure {
    pub(super) request_id: String,
    pub(super) timestamp: f64,
    pub(super) error_text: String,
    canceled: bool,
    blocked_reason: String,
    cors_error_status: Option<Cors>,
}

#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Cors {
    cors_error: String,
}

impl Failure {
    /// Whether a rule stopped it, ours or the page's own.
    pub(super) fn is_blocked(&self) -> bool {
        self.error_text == "net::ERR_BLOCKED_BY_CLIENT" || !self.blocked_reason.is_empty()
    }

    pub(super) fn words(&self) -> String {
        if let Some(cors) = &self.cors_error_status {
            return match cors.cors_error.as_str() {
                "MissingAllowOriginHeader" => {
                    "CORS: the server sends no access-control-allow-origin".into()
                }
                "AllowOriginMismatch" | "WildcardOriginNotAllowed" => {
                    "CORS: the server's access-control-allow-origin does not name this page".into()
                }
                "PreflightInvalidStatus" | "PreflightMissingAllowOriginHeader" => {
                    "CORS: the server does not answer the OPTIONS request before it".into()
                }
                "HeaderDisallowedByPreflightResponse" => {
                    "CORS: the server does not allow a header of it".into()
                }
                "MethodDisallowedByPreflightResponse" => {
                    "CORS: the server does not allow its method".into()
                }
                other => format!("CORS: {}", spaced(other)),
            };
        }
        if self.error_text == "net::ERR_BLOCKED_BY_CLIENT" {
            return "blocked by an address rule of durablebrowsers".into();
        }
        match self.blocked_reason.as_str() {
            "" => {}
            "csp" => return "blocked by the page's content security policy".into(),
            "mixed-content" => return "blocked: http on an https page".into(),
            other => return format!("blocked by the browser: {}", spaced(other)),
        }
        if self.canceled {
            return "canceled".into();
        }
        let code = self.error_text.trim_start_matches("net::ERR_");
        let hint = match code {
            "CONNECTION_REFUSED" => "nothing listens there",
            "NAME_NOT_RESOLVED" => "no such host",
            "INTERNET_DISCONNECTED" => "this computer is offline",
            "CONNECTION_TIMED_OUT" | "TIMED_OUT" => "the server did not answer",
            "CONNECTION_RESET" | "CONNECTION_CLOSED" | "EMPTY_RESPONSE" => {
                "the server closed the connection"
            }
            "SSL_PROTOCOL_ERROR" => "the server does not speak HTTPS there",
            "TOO_MANY_REDIRECTS" => "it is redirected in a circle",
            "FILE_NOT_FOUND" => "no such file",
            "UNSAFE_PORT" => "the browser never opens this port",
            "BLOCKED_BY_ORB" => "another site's answer is not of the asked type",
            "INSUFFICIENT_RESOURCES" => "too many requests at once",
            code if code.starts_with("CERT_") => "the server's certificate is not valid",
            _ => return code.chars().take(60).collect(),
        };
        format!("{code}: {hint}")
    }
}

/// `CorsDisabledScheme` and `inspector-stylesheet` as words.
fn spaced(name: &str) -> String {
    let mut out = String::new();
    for c in name.chars().take(60) {
        if c.is_ascii_uppercase() && !out.is_empty() {
            out.push(' ');
        }
        out.push(if c == '-' {
            ' '
        } else {
            c.to_ascii_lowercase()
        });
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn a_failure_is_said_in_words() {
        for (event, words, blocked) in [
            (
                json!({"errorText": "net::ERR_CONNECTION_REFUSED"}),
                "CONNECTION_REFUSED: nothing listens there",
                false,
            ),
            (
                json!({"errorText": "net::ERR_CERT_DATE_INVALID"}),
                "CERT_DATE_INVALID: the server's certificate is not valid",
                false,
            ),
            (
                json!({"errorText": "net::ERR_FAILED", "corsErrorStatus": {"corsError": "MissingAllowOriginHeader"}}),
                "CORS: the server sends no access-control-allow-origin",
                false,
            ),
            (
                json!({"errorText": "net::ERR_FAILED", "corsErrorStatus": {"corsError": "InvalidAllowCredentials"}}),
                "CORS: invalid allow credentials",
                false,
            ),
            (
                json!({"errorText": "net::ERR_BLOCKED_BY_CLIENT", "blockedReason": "inspector"}),
                "blocked by an address rule of durablebrowsers",
                true,
            ),
            (
                json!({"errorText": "", "blockedReason": "csp"}),
                "blocked by the page's content security policy",
                true,
            ),
            (
                json!({"errorText": "net::ERR_ABORTED", "canceled": true}),
                "canceled",
                false,
            ),
            (json!({"errorText": "net::ERR_ODD"}), "ODD", false),
        ] {
            let failure: Failure = serde_json::from_value(event).unwrap();
            assert_eq!(
                (failure.words().as_str(), failure.is_blocked()),
                (words, blocked)
            );
        }
    }
}
