//! durablebrowsers: the daemon that holds the browsers, the bridge an MCP client starts, and the command line.

mod ask;
mod bridge;
mod commands;
mod doctor;
mod folder;
mod guard;
mod link;
mod lock;
mod mcp;
mod owner;
mod places;
mod proof;
mod routes;
mod secrets;
mod serve;
mod spawn;
mod view;

use std::path::PathBuf;
use std::process::ExitCode;

use clap::{Args, Parser, Subcommand};

/// Real Chrome browsers for coding agents: they outlive the conversation, keep their logins and repair
/// themselves. Agents reach them over MCP; the window shows what they do.
#[derive(Parser)]
#[command(name = "durablebrowsers", version, disable_help_subcommand = true)]
struct Cli {
    /// The data folder, instead of ~/.durablebrowsers
    #[arg(long, global = true, value_name = "FOLDER")]
    data: Option<PathBuf>,

    /// The port `serve` takes when it is free; the other commands find the daemon by themselves
    #[arg(long, global = true, hide = true)]
    port: Option<u16>,

    #[command(subcommand)]
    command: Command,
}

#[derive(Subcommand)]
enum Command {
    /// Set Claude Code up: here, in WSL, or everywhere (`all`); without a place, say how things are
    Connect(ConnectArgs),
    /// Look for what is wrong, and with --fix put it right
    Doctor {
        #[arg(long)]
        fix: bool,
    },
    /// Say what runs
    Status {
        #[arg(long)]
        json: bool,
    },
    /// Start the daemon; an agent's call does it too
    Start,
    /// Stop the daemon; its browsers sleep and come back with the next call
    Stop,
    /// Keys for other programs that speak MCP over HTTP
    #[command(subcommand)]
    Key(KeyCommand),
    /// Passwords and one-time codes that an agent fills into logins and never sees
    #[command(subcommand)]
    Secret(SecretCommand),
    /// How often tools failed, and in which way
    Stats {
        #[arg(long, default_value_t = 7)]
        days: u32,
    },
    /// Speak MCP on standard input and output: what an MCP client starts
    Mcp(McpArgs),
    /// Run the daemon in this terminal
    Serve {
        /// An address whose page may look, for the page's development
        #[arg(long, hide = true)]
        dev_origin: Option<String>,
        /// One more switch for every browser
        #[arg(long = "chrome-arg", hide = true, allow_hyphen_values = true)]
        chrome_args: Vec<String>,
    },
    /// Print the version
    Version,
}

#[derive(Args)]
struct ConnectArgs {
    /// `all`, `windows`, `linux` or `wsl:<distribution>`
    place: Option<String>,
    /// Take it away again: the line, the skill and the key
    #[arg(long)]
    remove: bool,
    #[arg(long)]
    json: bool,
}

#[derive(Subcommand)]
enum KeyCommand {
    /// Make a key and print it, this one time
    Create { name: String },
    /// List the keys
    Ls,
    /// Make a key useless
    Revoke { id: String },
}

#[derive(Subcommand)]
enum SecretCommand {
    /// Store a secret or change one; its value is asked for, or read from standard input
    Set {
        name: String,
        /// Where it may be filled: example.com, *.example.com, localhost:5173. Again for more; they take the
        /// place of those it had
        #[arg(long = "site", value_name = "HOST", value_delimiter = ',')]
        sites: Vec<String>,
        /// It goes into a text or an e-mail field, as a user name, and may be seen on the screen
        #[arg(long)]
        text: bool,
        /// Ask for the seed of its one-time codes instead of its value
        #[arg(long)]
        code: bool,
        #[arg(hide = true)]
        rest: Vec<String>,
    },
    /// List the secrets, without their values
    Ls,
    /// Remove a secret
    Rm { name: String },
}

#[derive(Args)]
struct McpArgs {
    /// The client's label
    #[arg(long, default_value = "")]
    client: String,
    /// The program's name, when it is not to be the one it gives itself
    #[arg(long, default_value = "")]
    agent: String,
    /// The file that holds the key, instead of DURABLEBROWSERS_KEY_FILE or DURABLEBROWSERS_KEY
    #[arg(long)]
    key_file: Option<PathBuf>,
    /// A daemon at another address of this computer: a port forwarded over SSH. It proves that it knows the
    /// key, not that nobody stands between
    #[arg(long)]
    url: Option<String>,
}

fn main() -> ExitCode {
    let cli = Cli::parse_from(two_dashes(std::env::args()));
    let serves = matches!(cli.command, Command::Serve { .. });
    let level = std::env::var("DURABLEBROWSERS_LOG");
    let level = level.unwrap_or_else(|_| if serves { "info" } else { "error" }.to_string());
    tracing_subscriber::fmt()
        .with_env_filter(level)
        .with_writer(std::io::stderr)
        .with_ansi(false)
        .with_target(false)
        .init();
    let mut threads = if serves {
        tokio::runtime::Builder::new_multi_thread()
    } else {
        // One bridge runs for each agent: it stays small.
        tokio::runtime::Builder::new_current_thread()
    };
    let runtime = match threads.enable_all().build() {
        Ok(runtime) => runtime,
        Err(e) => {
            eprintln!("durablebrowsers: {e}");
            return ExitCode::FAILURE;
        }
    };
    let done = runtime.block_on(run(cli));
    // What still runs on the side is nobody's any more.
    runtime.shutdown_background();
    match done {
        Ok(()) => ExitCode::SUCCESS,
        Err(e) if serves => {
            tracing::error!("{e:#}");
            ExitCode::FAILURE
        }
        Err(e) => {
            eprintln!("durablebrowsers: {e:#}");
            ExitCode::FAILURE
        }
    }
}

async fn run(cli: Cli) -> anyhow::Result<()> {
    let data = match cli.data {
        Some(data) => std::path::absolute(data)?,
        None => std::env::home_dir()
            .ok_or_else(|| anyhow::anyhow!("no home folder: give --data"))?
            .join(".durablebrowsers"),
    };
    match cli.command {
        Command::Serve {
            dev_origin,
            chrome_args,
        } => {
            // Before anything is started, so that nothing outlives the daemon, however it ends.
            chrome::end_with_us()?;
            serve::serve(serve::Options {
                data,
                port: cli.port,
                dev_origin,
                chrome_args,
            })
            .await
        }
        Command::Start => commands::start(&data).await,
        Command::Stop => commands::stop(&data).await,
        Command::Status { json } => commands::status(&data, json).await,
        Command::Mcp(args) => commands::mcp(data, args).await,
        Command::Connect(args) => places::connect(&data, args).await,
        Command::Doctor { fix } => doctor::doctor(&data, fix).await,
        Command::Key(command) => commands::key(&data, command).await,
        Command::Secret(command) => secrets::secret(&data, command).await,
        Command::Stats { days } => commands::stats(&data, days).await,
        Command::Version => {
            println!("durablebrowsers {}", env!("CARGO_PKG_VERSION"));
            Ok(())
        }
    }
}

/// `-client` as `--client`: 1.x took both, and its lines are in configurations.
fn two_dashes(args: impl Iterator<Item = String>) -> impl Iterator<Item = String> {
    args.map(|arg| match arg.strip_prefix('-') {
        Some(name) if name.len() > 1 && !name.starts_with('-') => format!("-{arg}"),
        _ => arg,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_line_of_1_x_starts_the_bridge() {
        let line = "durablebrowsers -data C:/d mcp -client claude-code --port 4330 --agent codex";
        let cli = Cli::parse_from(two_dashes(line.split(' ').map(str::to_string)));
        assert_eq!(cli.data, Some("C:/d".into()));
        let Command::Mcp(args) = cli.command else {
            panic!("another command")
        };
        assert_eq!(
            (args.client.as_str(), args.agent.as_str()),
            ("claude-code", "codex")
        );
    }

    #[test]
    fn a_secret_is_set_without_its_value() {
        let line = "durablebrowsers secret set shop --site a.example,b.example --site c.example:8443 --code";
        let cli = Cli::parse_from(two_dashes(line.split(' ').map(str::to_string)));
        let Command::Secret(SecretCommand::Set {
            name,
            sites,
            text,
            code,
            rest,
        }) = cli.command
        else {
            panic!("another command")
        };
        assert_eq!(name, "shop");
        assert_eq!(sites, ["a.example", "b.example", "c.example:8443"]);
        assert!(!text && code && rest.is_empty());
    }

    #[test]
    fn the_command_line_is_sound() {
        <Cli as clap::CommandFactory>::command().debug_assert();
    }
}
