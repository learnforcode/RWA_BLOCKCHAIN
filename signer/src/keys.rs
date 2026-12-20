use std::{
    fs::File,
    io::{self, Read},
    path::Path,
};

use solana_sdk::signer::keypair::{read_keypair, Keypair};

/// 从 Solana JSON 密钥文件载入。文件内容是 64 字节数组。
pub fn load_keypair_file(path: impl AsRef<Path>) -> io::Result<Keypair> {
    let file = File::open(path)?;
    read_keypair(&mut io::BufReader::new(file))
        .map_err(|err| io::Error::new(io::ErrorKind::InvalidData, err.to_string()))
}

/// 从已打开的文件描述符载入，避免把密钥路径写进进程参数。
pub fn load_keypair_fd(fd: i32) -> io::Result<Keypair> {
    let path = format!("/dev/fd/{fd}");
    let mut file = File::open(path)?;
    let mut buf = Vec::new();
    file.read_to_end(&mut buf)?;
    read_keypair(&mut buf.as_slice())
        .map_err(|err| io::Error::new(io::ErrorKind::InvalidData, err.to_string()))
}

pub fn disable_core_dumps() {
    #[cfg(unix)]
    unsafe {
        let lim = libc::rlimit {
            rlim_cur: 0,
            rlim_max: 0,
        };
        libc::setrlimit(libc::RLIMIT_CORE, &lim);
    }
}
