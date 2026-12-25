/* A program of TestCodeStacks: prints its pid, waits for the startup file,
 * then saves the file argv[1] a few times. The test finds the lines by their
 * comments. */
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

static __attribute__((noinline)) int save_order(const char *path) {
    int fd = open(path, O_CREAT | O_WRONLY | O_TRUNC, 0644); /* the open */

    if (fd < 0)
        return 1;
    return close(fd);
}

static __attribute__((noinline)) int handle(const char *path) {
    int failed = save_order(path); /* the call */

    usleep(1); /* or the call would be a jump, and leave no frame */
    return failed;
}

int main(int argc, char **argv) {
    const char *startup = getenv("IORMESH_WORKLOAD_STARTUP_FILE");

    printf("%d\n", getpid());
    fflush(stdout);
    while (access(startup, F_OK))
        usleep(100000);
    for (int i = 0; i < 50; i++, usleep(100000))
        if (handle(argv[argc - 1]))
            return 1;
    return 0;
}
