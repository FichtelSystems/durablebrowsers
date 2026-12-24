//! Requests to a program on this computer, one after the other on one connection: no TLS, no proxy, no
//! redirect. Who proved itself on a connection is who gets what is sent on it.

use std::net::SocketAddr;
use std::time::Duration;

use http_body_util::{BodyExt, Empty, Limited};
use hyper::body::Bytes;
use hyper::client::conn::http1::{SendRequest, handshake};
use hyper::header::{AUTHORIZATION, HOST};
use hyper::{Method, Request};
use hyper_util::rt::TokioIo;
use serde::de::DeserializeOwned;
use tokio::net::TcpStream;

/// On this computer an answer is there at once, or something is wrong.
const ANSWER: Duration = Duration::from_secs(5);
const LARGEST: usize = 1 << 20;

#[derive(Debug)]
pub(crate) enum Lost {
    /// Nobody listens there, or not any more: nothing was sent.
    Nobody,
    Broken(String),
}

/// It is never opened again by itself: another program may listen there by then.
pub(crate) struct Connection {
    address: SocketAddr,
    sender: SendRequest<Empty<Bytes>>,
}

impl Connection {
    pub(crate) async fn open(address: SocketAddr) -> Result<Self, Lost> {
        let stream = tokio::time::timeout(ANSWER, TcpStream::connect(address)).await;
        let stream = stream.map_err(|_| Lost::Nobody)?;
        let stream = stream.map_err(|_| Lost::Nobody)?;
        let (sender, driver) = handshake(TokioIo::new(stream)).await.map_err(broken)?;
        // It ends when the sender is dropped.
        tokio::spawn(async move {
            let _ = driver.await;
        });
        Ok(Self { address, sender })
    }

    pub(crate) fn address(&self) -> SocketAddr {
        self.address
    }

    pub(crate) async fn ask<T: DeserializeOwned>(
        &mut self,
        method: Method,
        path: &str,
        bearer: Option<&str>,
    ) -> Result<T, Lost> {
        let asked = tokio::time::timeout(ANSWER, self.send(method, path, bearer)).await;
        let body = asked.unwrap_or_else(|_| Err(Lost::Broken("no answer".to_owned())))?;
        serde_json::from_slice(&body).map_err(|e| Lost::Broken(format!("not its answer: {e}")))
    }

    async fn send(
        &mut self,
        method: Method,
        path: &str,
        bearer: Option<&str>,
    ) -> Result<Bytes, Lost> {
        let mut request = Request::builder()
            .method(method)
            .uri(path)
            .header(HOST, self.address.to_string());
        if let Some(bearer) = bearer {
            request = request.header(AUTHORIZATION, format!("Bearer {bearer}"));
        }
        let request = request
            .body(Empty::<Bytes>::new())
            .map_err(|e| Lost::Broken(e.to_string()))?;
        self.sender.ready().await.map_err(|_| Lost::Nobody)?;
        let answer = self.sender.send_request(request).await;
        let answer = answer.map_err(|e| match e.is_canceled() {
            true => Lost::Nobody,
            false => broken(e),
        })?;
        let status = answer.status();
        if !status.is_success() {
            return Err(Lost::Broken(status.to_string()));
        }
        let body = Limited::new(answer.into_body(), LARGEST).collect().await;
        body.map(|body| body.to_bytes())
            .map_err(|e| Lost::Broken(e.to_string()))
    }
}

fn broken(e: hyper::Error) -> Lost {
    Lost::Broken(e.to_string())
}
