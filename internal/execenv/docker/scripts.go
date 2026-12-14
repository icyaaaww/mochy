package docker

// The shell side of the backend. Every script runs under the container's
// POSIX sh with its inputs as arguments, never interpolated. A process
// record is a directory under recBase:
//
//	out   merged output (pipe processes; a terminal's goes to its attach);
//	      with Keep, out and out.N are its segments, named by the offset
//	      of their first byte
//	keep  "keep segment" of a process started with Keep
//	tty   present for a terminal process
//	in    the bytes stdin reads, when given
//	exec  the Docker exec ID of the runner
//	go    created (mkdir, exclusive) by whichever comes first: the runner
//	      about to run the command, or a Kill fencing it
//	shim  "pid birth" of the runner, root "pid birth" of the command
//	exit  the seal "kind code size": x (exited), l (lost), a (aborted)
//
// A PID's identity is its kernel start time, field 22 of /proc/PID/stat,
// so a record whose PID was reused never names another process.

// recBase is where process records live, writable by any container user.
const recBase = "/tmp/.mochy-execenv"

// systemPath is the PATH the runner and the terminal helper run their own
// commands with, whatever the user's PATH holds.
const systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// prelude defines birth_of PID (the start time), alive PID (exists and is
// neither zombie nor dead), size_of FILE (nothing when it is missing),
// out_size REC (the offset past the output: the numerically last segment's
// start plus its size, listed again when that segment is deleted meanwhile;
// 0 when there is none, as for a record gone), nap SECONDS
// (a fractional sleep, or one second where sleep takes whole seconds),
// children_of PID (its children, from /proc) and seal REC LINE, which
// writes the seal once: a hard link is created only if exit does not exist
// yet, so the first writer wins.
const prelude = `
birth_of() { { read -r s < "/proc/$1/stat"; } 2>/dev/null || return 1; set -- ${s##*) }; shift 19; echo "$1"; }
alive() { { read -r stat < "/proc/$1/stat"; } 2>/dev/null || return 1; set -- ${stat##*) }; [ "$1" != Z ] && [ "$1" != X ]; }
size_of() { stat -c %s "$1" 2>/dev/null || { n=$( { wc -c < "$1"; } 2>/dev/null) && echo $((n)); }; }
out_size() {
  while :; do
    last=0
    for f in "$1"/out.*; do
      s=${f##*/out.}
      case $s in ''|*[!0-9]*) continue;; esac
      [ "$s" -gt "$last" ] && last=$s
    done
    f=$1/out; [ "$last" = 0 ] || f=$1/out.$last
    n=$(size_of "$f") && { echo $((last + n)); return 0; }
    [ "$last" = 0 ] && { echo 0; return 0; }
  done
}
nap() { sleep "$1" 2>/dev/null || sleep 1; }
children_of() {
  for status in /proc/[0-9]*/status; do
    child=""; owner=""
    while IFS=':' read -r key value; do
      case "$key" in
        Pid) child=${value##*[!0-9]} ;;
        PPid) owner=${value##*[!0-9]} ;;
      esac
    done < "$status" 2>/dev/null
    [ "$owner" = "$1" ] && printf '%s\n' "$child"
  done
}
seal() { t="$1/.x.$$"; printf '%s\n' "$2" > "$t" 2>/dev/null && ln "$t" "$1/exit" 2>/dev/null; rm -f "$t"; }
`

// claimScript $1=rec $2=tty(0|1) $3=stdin(0|1) $4=keep $5=segment claims
// the record: "new" when this call created it, "dup" when it existed.
// stdin is saved as in.
const claimScript = `umask 077
mkdir -p "${1%/*}" 2>/dev/null
if mkdir "$1" 2>/dev/null; then
  : > "$1/out" || exit 1
  [ "$4" -gt 0 ] && { printf '%s %s\n' "$4" "$5" > "$1/keep" || exit 1; }
  [ "$2" = 1 ] && { : > "$1/tty" || exit 1; }
  [ "$3" = 1 ] && { cat > "$1/in" || exit 1; }
  echo new
elif [ -d "$1" ]; then echo dup
else echo "cannot create $1" >&2; exit 1
fi
`

// setExecScript $1=rec $2=exec-id records the runner's exec.
const setExecScript = `printf '%s\n' "$2" > "$1/exec.t" && mv -f "$1/exec.t" "$1/exec"`

// failScript $1=rec $2=message seals a record whose runner could not start
// as a shell that cannot exec does: the message, then exit 127.
const failScript = prelude + `mkdir "$1/go" 2>/dev/null || exit 0
printf '%s\n' "$2" >> "$1/out"
seal "$1" "x 127 $(size_of "$1/out")"
`

// rootScript $1=rec $2...=argv is the command's own process: it records
// its pid and birth, then becomes the command. sh resets the runner's
// traps for it, so the command sees the default signal dispositions. The
// runner passes the command's stderr as fd 3, which is taken as fd 2 first.
const rootScript = prelude + `exec 2>&3 3>&-
printf '%s %s\n' "$$" "$(birth_of $$)" > "$1/root" || exit 127
shift
exec "$@"
`

// runnerScript $1=rec $2=rootScript $3...=argv is the exec's main process.
// It takes go (or exits: Kill fenced the key), records itself, runs the
// command in the foreground, collects pipe output for at most SealGrace (2s)
// after the command exits, and seals its exit code and the output size.
// A record with keep has its output written by rotate.
// shim appears whole, by a rename: a reader that found it empty would
// take the runner for dead and seal a live command lost.
// INT is caught, not ignored, so Ctrl-C on a terminal ends the command and
// not the runner, and the command (which execs) gets the default back.
// The subshell that waits for the command has /dev/null as stderr and the
// command's own stderr as fd 3: a shell reports a child that a signal killed
// ("Terminated") on its stderr, and that report is not the command's output.
const runnerScript = prelude + `umask 077
has_path=${PATH+1} user_path=$PATH
PATH=` + systemPath + `
rec=$1 root=$2; shift 2
keep=0 seg=0; [ -e "$rec/keep" ] && read -r keep seg < "$rec/keep"
run_root() {
  if [ -n "$has_path" ]; then
    PATH=$user_path /bin/sh -c "$root" sh "$rec" "$@"
  else
    unset PATH; /bin/sh -c "$root" sh "$rec" "$@"
  fi
}
# rotate copies stdin into segments, out first. A segment that reaches seg
# bytes starts the next, named by its offset, and the whole segments older
# than the newest keep bytes are deleted. dd reads with read(2) and keeps
# every byte; busybox head -c reads through stdio and drops what it read
# past its count. Each read takes at most bs bytes, and one dd makes no more
# reads than fit the segment's room (at least one), so a segment overshoots
# seg by less than bs, at most seg/8; a dd that adds nothing met the end. A
# segment that cannot be deleted stays, with the newer ones, until the next
# segment tries again.
rotate() {
  at=0 low=0 f=$rec/out
  bs=$((seg / 8)); [ "$bs" -gt 65536 ] && bs=65536
  while :; do
    # dd shares the open file position with us. Read it without forking
    # stat for every short batch while the pipe drains before the seal.
    n=0
    while [ "$n" -lt "$seg" ]; do
      was=$n; c=$(( (seg - n) / bs )); [ "$c" -lt 1 ] && c=1
      dd bs="$bs" count="$c" >&4 2>/dev/null
      read -r key n < /proc/self/fdinfo/4 && [ "$key" = pos: ] || n=$(size_of "$f") || return 0
      [ "$n" -gt "$was" ] || return 0
    done 4>> "$f" || return 0
    at=$((at + n)); f=$rec/out.$at
    # Queue completed segments' end offsets. A short read can make
    # segments unequal, so use their actual ends for whole-file deletion.
    set -- "$@" "$at"
    while [ "$#" -gt 0 ] && [ "$1" -le $((at - keep)) ]; do
      g=$rec/out.$low; [ "$low" = 0 ] && g=$rec/out
      rm -f "$g" || break
      low=$1
      shift
    done
  done
}
mkdir "$rec/go" 2>/dev/null || exit 0
printf '%s %s\n' "$$" "$(birth_of $$)" > "$rec/shim.t" && mv -f "$rec/shim.t" "$rec/shim" || exit 1
trap : INT
if [ -e "$rec/tty" ]; then
  (run_root "$@") 3>&2 2>/dev/null
  rc=$?
else
  mkfifo "$rec/pipe" || exit 1
  if [ "$keep" -gt 0 ]; then
    rotate < "$rec/pipe" 2>/dev/null &
  else
    cat < "$rec/pipe" >> "$rec/out" 2>/dev/null &
  fi
  writer=$!
  exec 3>"$rec/pipe"
  rm -f "$rec/pipe"
  if [ -e "$rec/in" ]; then
    (run_root "$@") < "$rec/in" >&3 2>/dev/null
  else
    (run_root "$@") < /dev/null >&3 2>/dev/null
  fi
  rc=$?
  exec 3>&-
  waited=0 cs=1
  while alive "$writer" && [ "$waited" -lt 200 ]; do
    rem=$((200 - waited)); [ "$cs" -gt "$rem" ] && cs=$rem
    nap "0.$((cs / 10))$((cs % 10))"
    waited=$((waited + cs))
    cs=$((cs * 2)); [ "$cs" -gt 20 ] && cs=20
  done
  if alive "$writer"; then
    # Stopped first, so rotate starts no dd while its children are listed.
    kill -STOP "$writer" 2>/dev/null
    for pid in $(children_of "$writer"); do kill -KILL "$pid" 2>/dev/null; done
  fi
  kill -KILL "$writer" 2>/dev/null
  wait "$writer" 2>/dev/null
fi
seal "$rec" "x $rc $(out_size "$rec")"
`

// pollScript $1=rec $2=off $3=max $4=wait-ms $5=pending-limit-s reads the
// record. It returns at once once the record is sealed or, with max above
// 0, has output past off, else after about wait-ms; max 0 waits for the
// seal alone. It prints one header line, then the data:
//
//	gone                      no record
//	bad SIZE                  off is past the output
//	K CODE SIZE EXEC N FROM   K is x, l or a (sealed), r (more output) or
//	                          w (nothing new); N bytes from FROM follow,
//	                          FROM past off when off was rotated away
//
// The data stops at the end of a segment. A record whose runner died
// without sealing it, or that no runner took for pending-limit seconds, is
// sealed lost here.
const pollScript = prelude + `rec=$1 off=$2 max=$3 wait=$4 limit=$5
shim_alive() {
  read -r sp sb < "$rec/shim" 2>/dev/null || return 1
  read -r s < "/proc/$sp/stat" 2>/dev/null || return 1
  set -- ${s##*) }; [ "$1" != Z ] && [ "$1" != X ] || return 1
  shift 19; [ "$1" = "$sb" ]
}
# locate FROM sets from (FROM, or the oldest kept offset when FROM was
# rotated away), at (the start of the segment holding from; empty when
# there is none) and nx (the next segment's start, or sz).
locate() {
  from=$1 at= nx=$sz lo=
  for f in "$rec/out" "$rec"/out.*; do
    s=${f##*/out}; s=${s#.}
    case $s in *[!0-9]*) continue;; esac
    [ -e "$f" ] || continue
    s=${s:-0}
    if [ -z "$lo" ] || [ "$s" -lt "$lo" ]; then lo=$s; fi
    if [ "$s" -le "$from" ]; then
      if [ -z "$at" ] || [ "$s" -gt "$at" ]; then at=$s; fi
    elif [ "$s" -lt "$nx" ]; then nx=$s
    fi
  done
  if [ -z "$at" ] && [ -n "$lo" ]; then locate "$lo"; fi
}
waited=0 cs=2 k=w c=0 sz=0
while :; do
  [ -d "$rec" ] || { echo gone; exit 0; }
  if [ -e "$rec/exit" ]; then read -r k c sz < "$rec/exit"; break; fi
  if [ -e "$rec/shim" ]; then
    if ! shim_alive; then seal "$rec" "l 0 $(out_size "$rec")"; continue; fi
    if [ "$max" -gt 0 ] && [ ! -e "$rec/tty" ]; then
      sz=$(out_size "$rec")
      [ "$sz" -gt "$off" ] && { k=r; break; }
    fi
  else
    age=$(( $(date +%s) - $(stat -c %Y "$rec/out" 2>/dev/null || date +%s) ))
    if [ "$age" -ge "$limit" ] && mkdir "$rec/go" 2>/dev/null; then seal "$rec" "l 0 0"; continue; fi
  fi
  [ "$waited" -ge "$wait" ] && break
  # The pause grows from 20ms to 200ms, so a long poll forks little.
  nap "0.$((cs / 10))$((cs % 10))"; waited=$((waited + cs * 10)); cs=$((cs * 2)); [ "$cs" -gt 20 ] && cs=20
done
[ "$off" -gt "$sz" ] && { echo "bad $sz"; exit 0; }
ex=-; [ -e "$rec/exec" ] && read -r ex < "$rec/exec"
# The segment is opened before the header goes out; one deleted since the
# listing is looked up again. A writer that outlived a lost seal may have
# deleted past the sealed size: the reply then ends at the seal.
opened=
while :; do
  locate "$off"
  [ "$from" -gt "$sz" ] && from=$sz
  end=$sz; [ "$nx" -lt "$end" ] && end=$nx
  n=$((end - from)); [ "$n" -gt "$max" ] && n=$max
  if [ -z "$at" ] || [ "$n" -le 0 ]; then echo "$k $c $sz $ex 0 $from"; exit 0; fi
  f=$rec/out; [ "$at" -gt 0 ] && f=$rec/out.$at
  { opened=1; echo "$k $c $sz $ex $n $from"; tail -c +$((from - at + 1)) | head -c "$n"; } 2>/dev/null < "$f"
  [ -n "$opened" ] && exit 0
  [ -e "$f" ] && { echo "cannot read $f" >&2; exit 1; }
done
`

// treePrelude reads the command's root from $1 (waiting up to $2 tenths of
// a second for it), checks its birth, and defines the tree walk freeze,
// which stops a tree top-down, so nothing forks away while it is walked,
// and lists it. An empty or zero marker, or a birth that no longer
// matches, leaves nothing to signal ("none").
// Release has already checked the seal before killing the runner. A reader
// can now seal it lost, which says nothing about the live command tree.
const treePrelude = prelude + `rec=$1 mode=$4
sealed() { [ "$mode" != release ] && [ -e "$rec/exit" ]; }
i=0
while [ ! -s "$rec/root" ] && ! sealed && [ "$i" -lt "$2" ]; do nap 0.1; i=$((i+1)); done
sealed && { echo done; exit 0; }
read -r root birth < "$rec/root" 2>/dev/null || { echo none; exit 0; }
case "$root" in (*[!0-9]*|''|0) echo none; exit 0;; esac
case "$birth" in (*[!0-9]*|''|0) echo none; exit 0;; esac
[ "$(birth_of "$root")" = "$birth" ] || { echo none; exit 0; }
freeze() {
  kill -STOP "$1" 2>/dev/null || return 0
  printf '%s\n' "$1"
  for child in $(children_of "$1"); do freeze "$child"; done
}
`

// killScript $1=rec $2=wait-tenths $3=grace-tenths stops a command: a key
// never started is fenced ("fenced"); otherwise the tree is frozen so
// nothing forks away while it is listed, every member gets TERM and is
// resumed, and whatever still runs after the grace is killed, children
// started meanwhile included ("killed").
const killScript = `umask 077
mkdir -p "${1%/*}" 2>/dev/null
mkdir "$1" 2>/dev/null && : > "$1/out"
if mkdir "$1/go" 2>/dev/null; then
  t="$1/.x.$$"; printf 'a 0 0\n' > "$t" && ln "$t" "$1/exit" 2>/dev/null; rm -f "$t"
  echo fenced; exit 0
fi
` + treePrelude + `
# A dead root no runner has sealed yet is the runner's to seal.
alive "$root" || { echo done; exit 0; }
tree=$(freeze "$root")
for pid in $tree; do kill -TERM "$pid" 2>/dev/null; kill -CONT "$pid" 2>/dev/null; done
tick=0
while :; do
  left=""
  for pid in $tree; do alive "$pid" && left="$left $pid"; done
  [ -z "$left" ] && break
  [ "$tick" -ge "$3" ] && break
  nap 0.1; tick=$((tick+1))
done
for pid in $left; do
  for member in $(freeze "$pid"); do kill -KILL "$member" 2>/dev/null; done
done
echo killed
`

// interruptScript $1=rec $2=wait-tenths sends SIGINT to the command tree,
// leaves first, as Ctrl-C on a terminal reaches the whole foreground job.
const interruptScript = `[ -d "$1" ] || { echo gone; exit 0; }
` + treePrelude + `
interrupt_tree() {
  for child in $(children_of "$1"); do interrupt_tree "$child"; done
  kill -INT "$1" 2>/dev/null || true
}
interrupt_tree "$root"
echo sent
`

// releaseScript $1=rec kills what still runs under the record at once and
// deletes the record. The record is renamed away first, so a runner still
// sealing writes into the renamed copy and the key reads as gone at once.
const releaseScript = prelude + `[ -d "$1" ] || { echo gone; exit 0; }
if ! mkdir "$1/go" 2>/dev/null && [ ! -e "$1/exit" ]; then
  # The runner goes first, so it seals nothing after the record is gone.
  read -r sp sb < "$1/shim" 2>/dev/null && [ "$(birth_of "$sp")" = "$sb" ] && kill -KILL "$sp" 2>/dev/null
  (set -- "$1" 10 0 release
` + treePrelude + `
  for pid in $(freeze "$root"); do kill -KILL "$pid" 2>/dev/null; done)
fi
t="$1.gone.$$"
mv "$1" "$t" 2>/dev/null || { [ -d "$1" ] && exit 1; echo gone; exit 0; }
rm -rf "$t"
echo released
`

// stdinScript $1=rec tells Process.Write what the key is.
const stdinScript = `[ -d "$1" ] || { echo gone; exit 0; }
[ -e "$1/exit" ] && { echo sealed; exit 0; }
[ -e "$1/tty" ] && echo tty || echo pipe
`

// probeScript prints $HOME, $SHELL, then each of bash, zsh and sh found.
const probeScript = `printf '%s\n%s\n' "$HOME" "$SHELL"
for s in bash zsh sh; do command -v "$s" >/dev/null 2>&1 && printf '%s\n' "$s"; done
exit 0
`

// writeScript $1=path writes stdin to the file itself: the shell's
// redirection follows a symlink, keeps a hard link's inode and an existing
// file's mode; a new file is created by the default umask, with its
// missing parents.
const writeScript = `d=${1%/*}
[ -z "$d" ] || [ -d "$d" ] || mkdir -p -- "$d" || exit 1
cat > "$1"
`

// removeScript $1=path removes a file, or an empty directory; exit 3 when
// nothing is there.
const removeScript = `if [ -d "$1" ] && [ ! -L "$1" ]; then rmdir -- "$1"
elif [ -e "$1" ] || [ -L "$1" ]; then rm -f -- "$1"
else exit 3
fi
`

// readDirScript $1=dir prints each child as "MODE SIZE MTIME NAME\0", MODE
// the raw st_mode in hex without following links; exit 3 when the dir is
// missing, 4 when it is not a directory.
const readDirScript = `[ -e "$1" ] || exit 3
[ -d "$1" ] || exit 4
cd -- "$1" || exit 1
for f in * .[!.]* ..?*; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  st=$(stat -c '%f %s %Y' -- "$f" 2>/dev/null) || continue
  printf '%s %s\0' "$st" "$f"
done
exit 0
`
