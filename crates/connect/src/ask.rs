//! The real try: a small MCP client that asks the bridge something only the daemon can answer.

use std::time::Duration;

use serde_json::{Value, json};
use tokio::io::{AsyncBufReadExt, AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt, BufReader};
use tokio::time::timeout;

use crate::heard::Heard;
use crate::system::Talk;
use crate::text::{last_line, short};

/// How long the bridge has to end by itself once its input is closed.
const GOODBYE: Duration = Duration::from_secs(2);

/// Says in words what failed.
pub(crate) async fn ask(talk: Talk, limit: Duration) -> Result<(), String> {
    let Talk {
        mut input,
        output,
        errors,
        program,
    } = talk;
    let errors = Heard::new(errors, 64 * 1024);
    let mut output = BufReader::new(output);
    let result = match timeout(limit, dialog(&mut input, &mut output)).await {
        Ok(result) => result,
        Err(_) => Err(format!(
            "it did not answer within {} seconds",
            limit.as_secs()
        )),
    };
    let _ = input.shutdown().await;
    drop(input);
    let _ = timeout(
        GOODBYE,
        tokio::io::copy(&mut output, &mut tokio::io::sink()),
    )
    .await;
    let result = match result {
        Ok(()) => Ok(()),
        Err(why) => {
            let said = last_line(&errors.all(GOODBYE).await);
            Err(if said.is_empty() {
                why
            } else {
                format!("{why} (it said: {said})")
            })
        }
    };
    drop(program);
    result
}

async fn dialog(
    input: &mut (impl AsyncWrite + Unpin),
    output: &mut BufReader<impl AsyncRead + Unpin>,
) -> Result<(), String> {
    let hello = json!({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-06-18",
        "capabilities": {},
        "clientInfo": {"name": "durablebrowsers-connect", "version": env!("CARGO_PKG_VERSION")},
    }});
    send(input, &hello).await?;
    answer(output, 1)
        .await
        .map_err(|why| format!("it did not answer the MCP handshake: {why}"))?;
    send(
        input,
        &json!({"jsonrpc": "2.0", "method": "notifications/initialized"}),
    )
    .await?;
    let call = json!({"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {
        "name": "browser_profiles",
        "arguments": {"action": "list"},
    }});
    send(input, &call).await?;
    let result = answer(output, 2)
        .await
        .map_err(|why| format!("the daemon was not reached: {why}"))?;
    if result["isError"] == true {
        let words = result["content"][0]["text"].as_str().unwrap_or("no reason");
        return Err(format!("the daemon refused the call: {}", one_line(words)));
    }
    Ok(())
}

async fn send(input: &mut (impl AsyncWrite + Unpin), message: &Value) -> Result<(), String> {
    let mut line = message.to_string().into_bytes();
    line.push(b'\n');
    let sent = async {
        input.write_all(&line).await?;
        input.flush().await
    };
    sent.await.map_err(|_| "it ended at once".to_owned())
}

/// The answer to one call; what else comes, notifications and lines that are no message, is passed over.
async fn answer(output: &mut BufReader<impl AsyncRead + Unpin>, id: u64) -> Result<Value, String> {
    loop {
        let mut line = Vec::new();
        let read = output.take(16 << 20).read_until(b'\n', &mut line).await;
        if !matches!(read, Ok(n) if n > 0) {
            return Err("it ended without an answer".to_owned());
        }
        let Ok(mut message) = serde_json::from_slice::<Value>(&line) else {
            continue;
        };
        if message["id"] != id {
            continue;
        }
        if let Some(words) = message["error"]["message"].as_str() {
            return Err(one_line(words));
        }
        return Ok(message["result"].take());
    }
}

fn one_line(words: &str) -> String {
    short(&words.split_whitespace().collect::<Vec<_>>().join(" "))
}
