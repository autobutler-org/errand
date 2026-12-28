# Docker is privileged here and sees the node's control groups. Left alone, it puts the containers that a
# job starts next to the pods, where the job's limits and CPU share do not hold for them.
own="$(sed -n 's/^0:://p' /proc/self/cgroup)"
pod="${own%/*}"
if [ -n "${pod}" ] && [ -e /sys/fs/cgroup/cgroup.controllers ]; then
  mkdir -p "/sys/fs/cgroup${pod}/docker"
  cat "/sys/fs/cgroup${own}/cpu.weight" > "/sys/fs/cgroup${pod}/docker/cpu.weight"
  set -- "$@" "--cgroup-parent=${pod}/docker"
fi
exec dockerd-entrypoint.sh "$@"
