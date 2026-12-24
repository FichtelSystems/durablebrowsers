//! `durablebrowsers secret`: what the owner stores for logins. A value comes from the terminal, unseen, or from
//! standard input, and goes to the daemon alone: a program's arguments are read by every other one.

use std::io::{BufRead, BufReader, IsTerminal, Read};
use std::path::Path;

use anyhow::{Context, bail};
use hyper::Method;
use serde_json::{Value, json};

use crate::SecretCommand;
use crate::ask::Ask;
use crate::commands::{since, text};

/// The most of standard input that is read.
const MOST: u64 = 16 << 10;

pub(crate) async fn secret(data: &Path, command: SecretCommand) -> anyhow::Result<()> {
    let ask = Ask::starting(data);
    match command {
        SecretCommand::Set {
            name,
            sites,
            text,
            code,
            rest,
        } => {
            if !rest.is_empty() {
                bail!(
                    "a value is no argument, which other programs can read: leave it out, and you are asked for it"
                );
            }
            let all = ask.owner(Method::GET, "/owner/secrets", None).await?;
            let known = all["secrets"].as_array().into_iter().flatten();
            let is_new = !known.into_iter().any(|s| s["name"] == name.as_str());
            if is_new && sites.is_empty() {
                bail!("a new secret needs the sites it may be filled on: --site example.com");
            }
            let what = match code {
                true => "the seed of its one-time codes (base32 or otpauth://…)",
                false => "its value",
            };
            let kept = if is_new { "" } else { "; nothing keeps it" };
            let typed = hidden(format!("{what}{kept}, not shown as you type: ")).await?;
            let mut body = json!({"name": name});
            if !sites.is_empty() {
                body["sites"] = json!(sites);
            }
            if text {
                body["kind"] = "text".into();
            }
            if !typed.is_empty() {
                body[if code { "code" } else { "value" }] = typed.into();
            }
            if body.as_object().is_some_and(|b| b.len() == 1) {
                bail!("nothing was typed, so nothing is changed");
            }
            let done = ask
                .owner(Method::POST, "/owner/secrets", Some(&body))
                .await?;
            let did = if done["new"] == true {
                "stored"
            } else {
                "changed"
            };
            println!("{did}: {}", line(&done["secret"]));
        }
        SecretCommand::Ls => {
            let all = ask.owner(Method::GET, "/owner/secrets", None).await?;
            let all = all["secrets"].as_array().cloned().unwrap_or_default();
            if all.is_empty() {
                println!("no secret yet: durablebrowsers secret set NAME --site HOST");
            }
            for secret in &all {
                println!("{}", line(secret));
            }
        }
        SecretCommand::Rm { name } => {
            let plain = |b: u8| b.is_ascii_alphanumeric() || b"_.-".contains(&b);
            if name.is_empty() || !name.bytes().all(plain) {
                bail!("that is no secret's name: durablebrowsers secret ls");
            }
            ask.owner(Method::DELETE, &format!("/owner/secrets/{name}"), None)
                .await?;
            println!("{name} is removed");
        }
    }
    Ok(())
}

/// A secret in one line, which says nothing of its value.
fn line(secret: &Value) -> String {
    let holds = match (secret["has_value"] == true, secret["has_code"] == true) {
        (true, true) => format!("{} and one-time codes", text(&secret["kind"])),
        (false, _) => "one-time codes".to_string(),
        _ => text(&secret["kind"]).to_string(),
    };
    let sites: Vec<&str> = (secret["sites"].as_array().into_iter().flatten())
        .map(text)
        .collect();
    let used = match secret["used"].as_i64() {
        None | Some(0) => "never used".to_string(),
        Some(_) => format!("used {} ago", since(&secret["used"])),
    };
    format!(
        "{:<20} {holds:<28} {} · {used}",
        text(&secret["name"]),
        sites.join(", ")
    )
}

/// A line that is typed without being shown, or the first one of what is piped in.
async fn hidden(prompt: String) -> anyhow::Result<String> {
    let read = tokio::task::spawn_blocking(move || {
        if std::io::stdin().is_terminal() {
            return rpassword::prompt_password(prompt);
        }
        first_line(std::io::stdin())
    });
    read.await?.context("the secret could not be read")
}

fn first_line(from: impl Read) -> std::io::Result<String> {
    let mut line = String::new();
    // An error of it says nothing of what was read.
    BufReader::new(from.take(MOST)).read_line(&mut line)?;
    line.truncate(line.trim_end_matches(['\r', '\n']).len());
    Ok(line)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_piped_value_is_the_first_line_as_it_is() {
        for (given, read) in [
            ("hunter22\n", "hunter22"),
            (" with spaces \r\nmore", " with spaces "),
            ("no end", "no end"),
            ("", ""),
        ] {
            assert_eq!(first_line(given.as_bytes()).unwrap(), read);
        }
    }

    #[test]
    fn a_line_says_what_a_secret_is() {
        let mut secret = json!({"name": "shop", "sites": ["shop.example", "*.shop.example"], "kind": "password",
            "has_value": true, "has_code": true, "used": 0});
        let said = line(&secret);
        assert!(
            said.starts_with("shop ") && said.contains(" password and one-time codes "),
            "{said}"
        );
        assert!(
            said.ends_with("shop.example, *.shop.example · never used"),
            "{said}"
        );
        secret["has_value"] = false.into();
        assert!(!line(&secret).contains("password"));
    }
}
