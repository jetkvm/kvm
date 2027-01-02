# Known failures

Faults of the JetKVM that the combined-load walk meets. Entries in `jetkvm/known-failures.jsonc` link to these sections. The walk passes with a known failure while it stays within the limits of its entry, and the report shows it as `KNOWN`.

<a id="kf-1"></a>

## kf-1: An unmount of a CD image loses a few key presses on a Linux host

### Problem

When the user unmounts a CD image, the host loses the keyboard and the mouse for approximately one second. Key presses and mouse moves in that time are lost. To reproduce, run `tools/combined_load/run.sh <bench> --list=short`.

### What is known

- Linux locks the drive while it uses the CD. The kernel then refuses the eject with `EBUSY`, and `ejectMassStorageImage` (`usb_mass_storage.go`) binds the USB controller again to force the eject. The host sees all USB devices of the KVM disconnect and connect.
- On 2027-01-02, both walks with a CD image lost 5 key presses in the judged second after the unmount.
- Release 0.5.12 has the same fault (checked on 2026-12-27).

### What the entries allow

For 4 seconds after the unmount: at most 10 lost key presses and 30 lost mouse moves in a second, in at most 2 seconds in succession. The tool finds a lost key approximately 3 seconds after it sent the key. Thus the entries can also cover a key that was lost directly before the unmount.

### Next step

- Eject an image that the host has locked, and keep the keyboard and the mouse connected.
