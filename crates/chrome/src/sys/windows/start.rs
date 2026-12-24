#![allow(unsafe_code)] // std cannot hand over a list of handles, nor make a job object.

use std::ffi::{OsString, c_void};
use std::io;
use std::os::windows::ffi::OsStrExt;
use std::os::windows::io::{AsRawHandle, FromRawHandle, IntoRawHandle, OwnedHandle};
use std::os::windows::process::ExitStatusExt;
use std::path::Path;
use std::process::ExitStatus;
use std::ptr::{null, null_mut};

use windows_sys::Win32::Foundation::{HANDLE, HANDLE_FLAG_INHERIT, SetHandleInformation};
use windows_sys::Win32::System::JobObjects::{
    AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
    SetInformationJobObject,
};
use windows_sys::Win32::System::Threading::{
    CREATE_NO_WINDOW, CreateProcessW, DeleteProcThreadAttributeList, EXTENDED_STARTUPINFO_PRESENT,
    GetCurrentProcess, GetExitCodeProcess, INFINITE, InitializeProcThreadAttributeList,
    PROC_THREAD_ATTRIBUTE_HANDLE_LIST, PROCESS_INFORMATION, STARTF_USESTDHANDLES, STARTUPINFOEXW,
    TerminateProcess, UpdateProcThreadAttribute, WaitForSingleObject,
};

use super::{checked, wide};
use crate::args::{add_switch, quote};
use crate::sys::Started;

/// The browser's process. Its handle keeps its number from being given out again.
pub(crate) struct Child {
    pid: u32,
    handle: OwnedHandle,
}

impl Child {
    pub(crate) fn pid(&self) -> u32 {
        self.pid
    }

    /// Blocks until the process has ended.
    pub(crate) fn wait(&self) -> ExitStatus {
        let mut code = 0;
        // SAFETY: the handle is open as long as `self` lives, and `code` outlives the call.
        unsafe {
            WaitForSingleObject(self.handle.as_raw_handle(), INFINITE);
            GetExitCodeProcess(self.handle.as_raw_handle(), &mut code);
        }
        ExitStatus::from_raw(code)
    }

    pub(crate) fn kill(&self) {
        // SAFETY: the handle is open as long as `self` lives.
        unsafe { TerminateProcess(self.handle.as_raw_handle(), 1) };
    }
}

/// Windows has no numbered descriptors to hand over: the browser is told its two handles by value, and
/// inherits those, its stdin, stdout and stderr, and nothing else of this process.
pub(crate) fn start(program: &Path, mut args: Vec<OsString>) -> io::Result<Started> {
    let (browser_reads, write) = io::pipe()?;
    let (read, browser_writes) = io::pipe()?;
    let (said, stderr) = io::pipe()?;
    let nothing = std::fs::File::options()
        .read(true)
        .write(true)
        .open("NUL")?;
    let handles: [HANDLE; 4] = [
        browser_reads.as_raw_handle(),
        browser_writes.as_raw_handle(),
        nothing.as_raw_handle(),
        stderr.as_raw_handle(),
    ];
    for handle in handles {
        // SAFETY: all four are open until the end of this function.
        checked(unsafe { SetHandleInformation(handle, HANDLE_FLAG_INHERIT, HANDLE_FLAG_INHERIT) })?;
    }
    let pipes = format!(
        "--remote-debugging-io-pipes={},{}",
        handles[0] as usize, handles[1] as usize
    );
    add_switch(&mut args, pipes);

    let mut line = Vec::new();
    quote(
        &program.as_os_str().encode_wide().collect::<Vec<_>>(),
        &mut line,
    );
    for arg in &args {
        line.push(b' ' as u16);
        quote(&arg.encode_wide().collect::<Vec<_>>(), &mut line);
    }
    line.push(0);
    let program = wide(program);

    let list = HandleList::new(&handles)?;
    let mut info = STARTUPINFOEXW::default();
    info.StartupInfo.cb = size_of::<STARTUPINFOEXW>() as u32;
    info.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
    info.StartupInfo.hStdInput = handles[2];
    info.StartupInfo.hStdOutput = handles[2];
    info.StartupInfo.hStdError = handles[3];
    info.lpAttributeList = list.pointer();
    let mut made = PROCESS_INFORMATION::default();
    // SAFETY: every pointer is to something that lives until after the call; both texts end in a zero and
    // `line` may be written to; `info` is the larger structure that the flag announces.
    checked(unsafe {
        CreateProcessW(
            program.as_ptr(),
            line.as_mut_ptr(),
            null(),
            null(),
            1,
            EXTENDED_STARTUPINFO_PRESENT | CREATE_NO_WINDOW,
            null(),
            null(),
            &raw const info.StartupInfo,
            &mut made,
        )
    })?;
    // SAFETY: the call above made both handles, and nobody else has them.
    let handle = unsafe {
        drop(OwnedHandle::from_raw_handle(made.hThread));
        OwnedHandle::from_raw_handle(made.hProcess)
    };
    Ok(Started {
        child: Child {
            pid: made.dwProcessId,
            handle,
        },
        read,
        write,
        said,
    })
}

/// The handles that a new process inherits.
struct HandleList<'a> {
    // Numbers of 8 bytes, for their alignment.
    room: Vec<u64>,
    _handles: &'a [HANDLE],
}

impl<'a> HandleList<'a> {
    fn new(handles: &'a [HANDLE]) -> io::Result<HandleList<'a>> {
        let mut size = 0;
        // SAFETY: without a list the call only says how much room one needs.
        unsafe { InitializeProcThreadAttributeList(null_mut(), 1, 0, &mut size) };
        let mut room = vec![0u64; size.div_ceil(8)];
        // SAFETY: `room` has the size that was asked for.
        checked(unsafe {
            InitializeProcThreadAttributeList(room.as_mut_ptr().cast(), 1, 0, &mut size)
        })?;
        let list = HandleList {
            room,
            _handles: handles,
        };
        // SAFETY: the list was made above, and the handles live as long as it does.
        checked(unsafe {
            UpdateProcThreadAttribute(
                list.pointer(),
                0,
                PROC_THREAD_ATTRIBUTE_HANDLE_LIST as usize,
                handles.as_ptr().cast(),
                size_of_val(handles),
                null_mut(),
                null(),
            )
        })?;
        Ok(list)
    }

    fn pointer(&self) -> *mut c_void {
        self.room.as_ptr().cast_mut().cast()
    }
}

impl Drop for HandleList<'_> {
    fn drop(&mut self) {
        // SAFETY: the list was made in `new`.
        unsafe { DeleteProcThreadAttributeList(self.pointer()) };
    }
}

/// Puts this process into a job that ends all of it, every browser too, when its last handle closes, and
/// that is when this process ends, however it does.
pub(crate) fn end_with_us() -> io::Result<()> {
    // SAFETY: a job without a name and without rights of its own.
    let job = unsafe { CreateJobObjectW(null(), null()) };
    if job.is_null() {
        return Err(io::Error::last_os_error());
    }
    // SAFETY: the call above made it, and nobody else has it.
    let job = unsafe { OwnedHandle::from_raw_handle(job) };
    let mut limits = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
    limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
    // SAFETY: `limits` is the structure its class names, and outlives the call.
    checked(unsafe {
        SetInformationJobObject(
            job.as_raw_handle(),
            JobObjectExtendedLimitInformation,
            (&raw const limits).cast(),
            size_of_val(&limits) as u32,
        )
    })?;
    // SAFETY: both handles are open.
    checked(unsafe { AssignProcessToJobObject(job.as_raw_handle(), GetCurrentProcess()) })?;
    // Left open: closed now, it would end this process.
    let _ = job.into_raw_handle();
    Ok(())
}
