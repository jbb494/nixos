{ ... }:

# FIXME: this is a hack, not a fix. The built-in keyboard (atkbd on serio0, behind the i8042 controller) often fails to
# come back after waking from s2idle: the kernel logs "atkbd serio0: Failed to deactivate keyboard" then "Failed to
# enable keyboard", and the laptop keyboard stays dead while USB keyboards work (8 failures out of 12 resumes on BIOS
# N.1.20GOS04, 01/08/2026). Closing and reopening the lid only sometimes recovers it. The real fix belongs in the
# firmware (ask Slimbook for a newer BIOS) or in i8042 kernel params (i8042.reset=1 i8042.nomux=1, untested). Until
# then, unbind and rebind atkbd after every resume, which is the manual recovery that worked by hand. Drop this module
# once the keyboard survives resume without it.
{
  powerManagement.resumeCommands = ''
    echo -n serio0 > /sys/bus/serio/drivers/atkbd/unbind || true
    echo -n serio0 > /sys/bus/serio/drivers/atkbd/bind || true
  '';
}
