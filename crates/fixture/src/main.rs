//! The test site as a program: `cargo run -p fixture -- --port 8123`.

#[tokio::main]
async fn main() -> std::io::Result<()> {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let port = match args.iter().map(String::as_str).collect::<Vec<_>>()[..] {
        [] => 0,
        ["--port", port] if port.parse::<u16>().is_ok() => port.parse().unwrap_or(0),
        _ => {
            eprintln!("usage: fixture [--port 8123]");
            std::process::exit(2);
        }
    };
    let site = fixture::Site::start_on(port).await?;
    println!("{}", site.url());
    for page in fixture::pages() {
        println!("  {:<20} {}", page.path, page.title);
    }
    tokio::signal::ctrl_c().await
}
