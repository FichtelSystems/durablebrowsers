//! Serves the test site for whoever tries something by hand: `cargo run -p fixture --example serve -- 8099`.

#[tokio::main]
async fn main() -> std::io::Result<()> {
    let port = std::env::args().nth(1).and_then(|p| p.parse().ok());
    let site = fixture::Site::start_on(port.unwrap_or(0)).await?;
    println!("{}", site.url());
    std::future::pending().await
}
