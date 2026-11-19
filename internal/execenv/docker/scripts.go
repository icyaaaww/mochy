package docker

// The shell side of the backend. Every script runs under the container's
// POSIX sh with its inputs as arguments, never interpolated. A process
// record is a directory under recBase:
//
//	out   merged output (pipe processes; a terminal's goes to its attach)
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
// neither zombie nor dead), size_of FILE, nap SECONDS (a fractional sleep,
// or one second where sleep takes whole seconds) and seal REC LINE, which
// writes the seal once: a hard link is created only if exit does not exist
// yet, so the first writer wins.
const prelude = `
birth_of() { { read -r s < "/proc/$1/stat"; } 2>/dev/null || return 1; set -- ${s##*) }; shift 19; echo "$1"; }
alive() { { read -r stat < "/proc/$1/stat"; } 2>/dev/null || return 1; set -- ${stat##*) }; [ "$1" != Z ] && [ "$1" != X ]; }
size_of() { stat -c %s "$1" 2>/dev/null || { n=$(wc -c < "$1") && echo $((n)); }; }
nap() { sleep "$1" 2>/dev/null || sleep 1; }
seal() { t="$1/.x.$$"; printf '%s\n' "$2" > "$t" 2>/dev/null && ln "$t" "$1/exit" 2>/dev/null; rm -f "$t"; }
`

// claimScript $1=rec $2=tty(0|1) $3=stdin(0|1) claims the record: "new"
// when this call created it, "dup" when it existed. stdin is saved as in.
const claimScript = `umask 077
mkdir -p "${1%/*}" 2>/dev/null
if mkdir "$1" 2>/dev/null; then
  : > "$1/out" || exit 1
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
run_root() {
  if [ -n "$has_path" ]; then
    PATH=$user_path /bin/sh -c "$root" sh "$rec" "$@"
  else
    unset PATH; /bin/sh -c "$root" sh "$rec" "$@"
  fi
}
mkdir "$rec/go" 2>/dev/null || exit 0
printf '%s %s\n' "$$" "$(birth_of $$)" > "$rec/shim.t" && mv -f "$rec/shim.t" "$rec/shim" || exit 1
trap : INT
if [ -e "$rec/tty" ]; then
  (run_root "$@") 3>&2 2>/dev/null
  rc=$?
else
  mkfifo "$rec/pipe" || exit 1
  cat < "$rec/pipe" >> "$rec/out" 2>/dev/null &
  catpid=$!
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
  while alive "$catpid" && [ "$waited" -lt 200 ]; do
    rem=$((200 - waited)); [ "$cs" -gt "$rem" ] && cs=$rem
    nap "0.$((cs / 10))$((cs % 10))"
    waited=$((waited + cs))
    cs=$((cs * 2)); [ "$cs" -gt 20 ] && cs=20
  done
  kill -KILL "$catpid" 2>/dev/null
  wait "$catpid" 2>/dev/null
fi
seal "$rec" "x $rc $(size_of "$rec/out")"
`

// pollScript $1=rec $2=off $3=max $4=wait-ms $5=pending-limit-s reads the
// record. It returns at once once the record is sealed or, with max above
// 0, has output past off, else after about wait-ms; max 0 waits for the
// seal alone. It prints one header line, then the data:
//
//	gone                      no record
//	bad SIZE                  off is past the output
//	K CODE SIZE EXEC N        K is x, l or a (sealed), r (more output) or
//	                          w (nothing new); N bytes from off follow
//
// A record whose runner died without sealing it, or that no runner took
// for pending-limit seconds, is sealed lost here.
const pollScript = prelude + `rec=$1 off=$2 max=$3 wait=$4 limit=$5
shim_alive() {
  read -r sp sb < "$rec/shim" 2>/dev/null || return 1
  read -r s < "/proc/$sp/stat" 2>/dev/null || return 1
  set -- ${s##*) }; [ "$1" != Z ] && [ "$1" != X ] || return 1
  shift 19; [ "$1" = "$sb" ]
}
waited=0 cs=2 k=w c=0 sz=0
while :; do
  [ -d "$rec" ] || { echo gone; exit 0; }
  if [ -e "$rec/exit" ]; then read -r k c sz < "$rec/exit"; break; fi
  if [ -e "$rec/shim" ]; then
    if ! shim_alive; then seal "$rec" "l 0 $(size_of "$rec/out")"; continue; fi
    if [ "$max" -gt 0 ] && [ ! -e "$rec/tty" ]; then
      sz=$(size_of "$rec/out")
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
n=$((sz - off)); [ "$n" -gt "$max" ] && n=$max
ex=-; [ -e "$rec/exec" ] && read -r ex < "$rec/exec"
echo "$k $c $sz $ex $n"
[ "$n" -gt 0 ] && tail -c +$((off + 1)) "$rec/out" | head -c "$n"
exit 0
`

// treePrelude reads the command's root from $1 (waiting up to $2 tenths of
// a second for it), checks its birth, and defines the tree walks:
// children_of lists a process's children from /proc; alive tells live
// processes from zombies; freeze stops a tree top-down, so nothing forks
// away while it is walked, and lists it. An empty or zero marker, or a
// birth that no longer matches, leaves nothing to signal ("none").
const treePrelude = prelude + `rec=$1
i=0
while [ ! -s "$rec/root" ] && [ ! -e "$rec/exit" ] && [ "$i" -lt "$2" ]; do nap 0.1; i=$((i+1)); done
[ -e "$rec/exit" ] && { echo done; exit 0; }
read -r root birth < "$rec/root" 2>/dev/null || { echo none; exit 0; }
case "$root" in (*[!0-9]*|''|0) echo none; exit 0;; esac
case "$birth" in (*[!0-9]*|''|0) echo none; exit 0;; esac
[ "$(birth_of "$root")" = "$birth" ] || { echo none; exit 0; }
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
  (set -- "$1" 10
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
