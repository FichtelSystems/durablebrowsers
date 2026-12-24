//! A client without the bridge: a key, and MCP over HTTP.

use std::io::{Read, Write};
use std::net::TcpStream;
use std::path::Path;

use serde_json::{Value, json};

use super::Said;

pub(crate) struct Keyed {
    address: String,
    headers: String,
}

impl Keyed {
    pub(crate) fn new(data: &Path, project: &Path, key: &str) -> Keyed {
        let address = std::fs::read_to_string(data.join("daemon.addr")).expect("a daemon runs");
        let project = project.to_string_lossy().replace('\\', "/");
        let wrong = "0".repeat(64);
        Keyed {
            headers: format!(
                "Host: {address}\r\nAuthorization: Bearer {key}\r\nDurable-Client: far\r\nDurable-Instance: far\r\n\
                 Durable-Project: {project}\r\nDurable-Project-Proof: {wrong}\r\nConnection: close\r\n"
            ),
            address,
        }
    }

    fn call(&self, tool: &str, args: &Value) -> Said {
        let name = format!("browser_{tool}");
        let body = json!({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
            "params": {"name": name, "arguments": args}})
        .to_string();
        let mut stream = TcpStream::connect(&self.address).expect("it listens");
        let head = format!(
            "POST /mcp HTTP/1.1\r\n{}Content-Length: {}\r\n\r\n",
            self.headers,
            body.len()
        );
        stream.write_all(head.as_bytes()).expect("it reads");
        stream.write_all(body.as_bytes()).expect("it reads");
        let mut answer = String::new();
        stream.read_to_string(&mut answer).expect("it answers");
        let (_, body) = answer.split_once("\r\n\r\n").expect("a body");
        Said::of(&serde_json::from_str(body).expect("JSON"))
    }

    /// A call that has to work.
    pub(crate) fn does(&self, tool: &str, args: Value) -> Said {
        let said = self.call(tool, &args);
        assert!(!said.failed, "{tool} {args}: {}", said.text);
        said
    }

    /// A call that is refused because it would use a file.
    pub(crate) fn may_not(&self, tool: &str, args: Value) {
        let said = self.call(tool, &args);
        assert!(
            said.failed && said.text.contains("durablebrowsers mcp"),
            "{tool} {args}: {}",
            said.text
        );
    }
}
