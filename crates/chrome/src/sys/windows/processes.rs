#![allow(unsafe_code)] // What another process is, only Windows itself says.

use std::ffi::c_void;
use std::io;
use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
use std::path::Path;
use std::ptr::null_mut;
use std::time::{Duration, SystemTime};

use windows_sys::Wdk::System::Threading::{
    NtQueryInformationProcess, ProcessCommandLineInformation,
};
use windows_sys::Win32::Foundation::{
    ERROR_INVALID_PARAMETER, ERROR_NO_MORE_FILES, FILETIME, INVALID_HANDLE_VALUE, UNICODE_STRING,
};
use windows_sys::Win32::Storage::FileSystem::{
    GetFileVersionInfoSizeW, GetFileVersionInfoW, VS_FIXEDFILEINFO, VerQueryValueW,
};
use windows_sys::Win32::System::Diagnostics::ToolHelp::{
    CreateToolhelp32Snapshot, PROCESSENTRY32W, Process32FirstW, Process32NextW, TH32CS_SNAPPROCESS,
};
use windows_sys::Win32::System::ProcessStatus::{
    K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS_EX2,
};
use windows_sys::Win32::System::SystemInformation::{GlobalMemoryStatusEx, MEMORYSTATUSEX};
use windows_sys::Win32::System::Threading::{
    GetProcessTimes, OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_TERMINATE,
    TerminateProcess,
};

use super::{checked, wide};
use crate::args::split;
use crate::folder::Proc;

pub(crate) fn processes() -> io::Result<Vec<Proc>> {
    // SAFETY: a call with two numbers.
    let snapshot = unsafe { CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0) };
    if snapshot == INVALID_HANDLE_VALUE {
        return Err(io::Error::last_os_error());
    }
    // SAFETY: the call above made it, and nobody else has it.
    let snapshot = unsafe { OwnedHandle::from_raw_handle(snapshot) };
    let mut entry = PROCESSENTRY32W {
        dwSize: size_of::<PROCESSENTRY32W>() as u32,
        ..Default::default()
    };
    let mut found = Vec::new();
    // SAFETY: the snapshot is open, and `entry` says its own size.
    let mut more = checked(unsafe { Process32FirstW(snapshot.as_raw_handle(), &mut entry) });
    while more.is_ok() {
        if entry.th32ProcessID != 0 {
            let process = open(entry.th32ProcessID, PROCESS_QUERY_LIMITED_INFORMATION).ok();
            let process = process.as_ref();
            found.push(Proc {
                pid: entry.th32ProcessID,
                parent: entry.th32ParentProcessID,
                created: process.and_then(times).map_or(0, |t| t.created),
                args: process
                    .and_then(command_line)
                    .map(|line| split(&line))
                    .unwrap_or_default(),
            });
        }
        // SAFETY: as above.
        more = checked(unsafe { Process32NextW(snapshot.as_raw_handle(), &mut entry) });
    }
    match more {
        Err(e) if e.raw_os_error() != Some(ERROR_NO_MORE_FILES as i32) => Err(e),
        _ => Ok(found),
    }
}

fn open(pid: u32, rights: u32) -> io::Result<OwnedHandle> {
    // SAFETY: a call with numbers.
    let handle = unsafe { OpenProcess(rights, 0, pid) };
    if handle.is_null() {
        return Err(io::Error::last_os_error());
    }
    // SAFETY: the call above made it, and nobody else has it.
    Ok(unsafe { OwnedHandle::from_raw_handle(handle) })
}

struct Times {
    created: u64,
    cpu: Duration,
}

fn times(process: &OwnedHandle) -> Option<Times> {
    let mut t = [FILETIME::default(); 4];
    let [created, exited, kernel, user] = &mut t;
    // SAFETY: the handle is open, and the four outlive the call.
    checked(unsafe { GetProcessTimes(process.as_raw_handle(), created, exited, kernel, user) })
        .ok()?;
    // In steps of 100 nanoseconds.
    let [created, _, kernel, user] =
        t.map(|t| u64::from(t.dwHighDateTime) << 32 | u64::from(t.dwLowDateTime));
    Some(Times {
        created,
        cpu: Duration::from_nanos((kernel + user) * 100),
    })
}

/// `None` for a process that may not be read, or that is ending.
fn command_line(process: &OwnedHandle) -> Option<String> {
    let mut need = 0u32;
    // SAFETY: without room the call only says how much it needs.
    unsafe {
        NtQueryInformationProcess(
            process.as_raw_handle(),
            ProcessCommandLineInformation,
            null_mut(),
            0,
            &mut need,
        )
    };
    if (need as usize) < size_of::<UNICODE_STRING>() {
        return None;
    }
    let mut room = vec![0u64; (need as usize).div_ceil(8)];
    // SAFETY: `room` is at least as large as the size that is passed.
    let status = unsafe {
        NtQueryInformationProcess(
            process.as_raw_handle(),
            ProcessCommandLineInformation,
            room.as_mut_ptr().cast(),
            need,
            &mut need,
        )
    };
    if status < 0 {
        return None;
    }
    // SAFETY: the call filled `room` with this structure, whose text lies behind it in the same room;
    // `room` is aligned for it and lives to the end of this function.
    let text = unsafe {
        let text = &*room.as_ptr().cast::<UNICODE_STRING>();
        if text.Buffer.is_null() || text.Length == 0 {
            return None;
        }
        std::slice::from_raw_parts(text.Buffer, usize::from(text.Length) / 2)
    };
    Some(String::from_utf16_lossy(text))
}

/// Ends the process unless it is another one by now; false when it is gone.
pub(crate) fn end(pid: u32, created: u64, same: &dyn Fn(&[String]) -> bool) -> io::Result<bool> {
    let process = match open(pid, PROCESS_TERMINATE | PROCESS_QUERY_LIMITED_INFORMATION) {
        Ok(process) => process,
        Err(e) if e.raw_os_error() == Some(ERROR_INVALID_PARAMETER as i32) => return Ok(false),
        Err(e) => return Err(e),
    };
    // From here on the handle keeps the number from being given out again.
    if times(&process).is_none_or(|t| t.created != created)
        || !command_line(&process).is_some_and(|line| same(&split(&line)))
    {
        return Ok(false);
    }
    // SAFETY: the handle is open.
    checked(unsafe { TerminateProcess(process.as_raw_handle(), 1) })?;
    Ok(true)
}

/// The memory nobody shares with it, and the processor time so far.
pub(crate) fn usage(pid: u32, created: u64) -> Option<(u64, Duration)> {
    let process = open(pid, PROCESS_QUERY_LIMITED_INFORMATION).ok()?;
    let times = times(&process).filter(|t| t.created == created)?;
    let mut memory = PROCESS_MEMORY_COUNTERS_EX2 {
        cb: size_of::<PROCESS_MEMORY_COUNTERS_EX2>() as u32,
        ..Default::default()
    };
    // SAFETY: the larger structure begins with the one of the signature, and its size is passed.
    checked(unsafe {
        K32GetProcessMemoryInfo(process.as_raw_handle(), (&raw mut memory).cast(), memory.cb)
    })
    .ok()?;
    Some((memory.PrivateWorkingSetSize as u64, times.cpu))
}

pub(crate) fn total_memory() -> u64 {
    let mut memory = MEMORYSTATUSEX {
        dwLength: size_of::<MEMORYSTATUSEX>() as u32,
        ..Default::default()
    };
    // SAFETY: the structure says its own size.
    unsafe { GlobalMemoryStatusEx(&mut memory) };
    memory.ullTotalPhys
}

/// What the program's file says of itself. While an update waits beside it, that is the older version,
/// and the one a start runs.
pub(crate) fn version_of(program: &Path, _changed: Option<SystemTime>) -> Option<String> {
    let path = wide(program);
    // SAFETY: the path ends in a zero.
    let size = unsafe { GetFileVersionInfoSizeW(path.as_ptr(), null_mut()) };
    if size == 0 {
        return None;
    }
    let mut room = vec![0u64; (size as usize).div_ceil(8)];
    let mut fixed: *mut c_void = null_mut();
    let mut length = 0;
    // SAFETY: `room` has the size that was asked for.
    checked(unsafe { GetFileVersionInfoW(path.as_ptr(), 0, size, room.as_mut_ptr().cast()) })
        .ok()?;
    // SAFETY: `room` was filled above; the answer is a place inside it.
    checked(unsafe {
        VerQueryValueW(
            room.as_ptr().cast(),
            wide("\\").as_ptr(),
            &mut fixed,
            &mut length,
        )
    })
    .ok()?;
    if fixed.is_null() || (length as usize) < size_of::<VS_FIXEDFILEINFO>() {
        return None;
    }
    // SAFETY: the root block is this structure, and `room` still lives.
    let info = unsafe { fixed.cast::<VS_FIXEDFILEINFO>().read_unaligned() };
    let [high, low] = [info.dwFileVersionMS, info.dwFileVersionLS];
    Some(format!(
        "{}.{}.{}.{}",
        high >> 16,
        high & 0xffff,
        low >> 16,
        low & 0xffff
    ))
}
