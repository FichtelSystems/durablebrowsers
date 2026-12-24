#![allow(unsafe_code)] // Processes, handles and messages are Windows' own.

use std::io;
use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
use std::ptr::null_mut;

use windows_sys::Wdk::System::Threading::{
    NtQueryInformationProcess, ProcessCommandLineInformation,
};
use windows_sys::Win32::Foundation::{
    ERROR_INVALID_PARAMETER, HANDLE_FLAG_INHERIT, INVALID_HANDLE_VALUE, SetHandleInformation,
    UNICODE_STRING, WAIT_OBJECT_0,
};
use windows_sys::Win32::System::Console::{GetStdHandle, STD_ERROR_HANDLE, STD_OUTPUT_HANDLE};
use windows_sys::Win32::System::Diagnostics::ToolHelp::{
    CreateToolhelp32Snapshot, PROCESSENTRY32W, Process32FirstW, Process32NextW, TH32CS_SNAPPROCESS,
};
use windows_sys::Win32::System::Threading::{
    OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_SYNCHRONIZE, PROCESS_TERMINATE,
    QueryFullProcessImageNameW, TerminateProcess, WaitForSingleObject,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    ASFW_ANY, AllowSetForegroundWindow, HWND_BROADCAST, SMTO_ABORTIFHUNG, SendMessageTimeoutW,
    WM_SETTINGCHANGE,
};

use crate::setup::{Process, split};

fn checked(result: i32) -> io::Result<()> {
    if result == 0 {
        Err(io::Error::last_os_error())
    } else {
        Ok(())
    }
}

/// Those this person may look at.
pub(crate) fn processes() -> Vec<Process> {
    // SAFETY: a call with two numbers.
    let snapshot = unsafe { CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0) };
    if snapshot == INVALID_HANDLE_VALUE {
        return Vec::new();
    }
    // SAFETY: the call above made it, and nobody else has it.
    let snapshot = unsafe { OwnedHandle::from_raw_handle(snapshot) };
    let mut entry = PROCESSENTRY32W {
        dwSize: size_of::<PROCESSENTRY32W>() as u32,
        ..Default::default()
    };
    let mut found = Vec::new();
    // SAFETY: the snapshot is open, and `entry` says its own size.
    let mut more = unsafe { Process32FirstW(snapshot.as_raw_handle(), &mut entry) };
    while more != 0 {
        found.extend(look(entry.th32ProcessID));
        // SAFETY: as above.
        more = unsafe { Process32NextW(snapshot.as_raw_handle(), &mut entry) };
    }
    found
}

fn look(pid: u32) -> Option<Process> {
    let process = open(pid, PROCESS_QUERY_LIMITED_INFORMATION).ok()?;
    let args = command_line(&process).map(|line| split(&line));
    Some(Process {
        pid,
        program: program(&process)?,
        args: args.unwrap_or_default().into_iter().skip(1).collect(),
    })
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

/// Where its file is now, also after that was renamed.
fn program(process: &OwnedHandle) -> Option<std::path::PathBuf> {
    let mut room = [0u16; 4096];
    let mut length = room.len() as u32;
    // SAFETY: the handle is open, and `length` says how much room there is.
    let done = unsafe {
        QueryFullProcessImageNameW(process.as_raw_handle(), 0, room.as_mut_ptr(), &mut length)
    };
    checked(done).ok()?;
    let path = String::from_utf16_lossy(&room[..length as usize]);
    Some(path.into())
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

/// Ends the process unless its number is another's by now, and waits until it is gone.
pub(crate) fn end(wanted: &Process) -> io::Result<()> {
    let rights = PROCESS_TERMINATE | PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_SYNCHRONIZE;
    let process = match open(wanted.pid, rights) {
        Ok(process) => process,
        Err(e) if e.raw_os_error() == Some(ERROR_INVALID_PARAMETER as i32) => return Ok(()),
        Err(e) => return Err(e),
    };
    // From here on the handle keeps the number from being given out again.
    if look(wanted.pid).as_ref() != Some(wanted) {
        return Ok(());
    }
    // SAFETY: the handle is open.
    let ended = checked(unsafe { TerminateProcess(process.as_raw_handle(), 1) });
    // SAFETY: as above.
    let gone = unsafe { WaitForSingleObject(process.as_raw_handle(), 10_000) } == WAIT_OBJECT_0;
    match ended {
        _ if gone => Ok(()),
        Ok(()) => Err(io::ErrorKind::TimedOut.into()),
        Err(e) => Err(e),
    }
}

/// The program that is started next may put its window in front, as this one may.
pub(crate) fn let_forward() {
    // SAFETY: a call with a number.
    unsafe { AllowSetForegroundWindow(ASFW_ANY) };
}

/// What this program starts inherits no pipe of whoever started this one, who may wait for its end.
pub(crate) fn keep_own_output() {
    for which in [STD_OUTPUT_HANDLE, STD_ERROR_HANDLE] {
        // SAFETY: calls with a number and a handle of this process, which may be none.
        unsafe { SetHandleInformation(GetStdHandle(which), HANDLE_FLAG_INHERIT, 0) };
    }
}

pub(crate) fn environment_changed() {
    let what: Vec<u16> = "Environment".encode_utf16().chain([0]).collect();
    // SAFETY: the text ends in a zero and outlives the call.
    unsafe {
        SendMessageTimeoutW(
            HWND_BROADCAST,
            WM_SETTINGCHANGE,
            0,
            what.as_ptr() as isize,
            SMTO_ABORTIFHUNG,
            2_000,
            null_mut(),
        )
    };
}
