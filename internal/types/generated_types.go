// Code generated - don't change manually!
package types

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sync"
)

type EventType uint32
type TraceId uint32

// SyscallFamily is the broad runtime grouping for a syscall tracepoint.
type SyscallFamily string

const (
	FamilyNetwork  SyscallFamily = "Network"
	FamilyMemory   SyscallFamily = "Memory"
	FamilySignals  SyscallFamily = "Signals"
	FamilySched    SyscallFamily = "Sched"
	FamilyIPC      SyscallFamily = "IPC"
	FamilyTime     SyscallFamily = "Time"
	FamilyProcess  SyscallFamily = "Process"
	FamilySecurity SyscallFamily = "Security"
	FamilyFS       SyscallFamily = "FS"
	FamilyPolling  SyscallFamily = "Polling"
	FamilyAIO      SyscallFamily = "AIO"
	FamilyMisc     SyscallFamily = "Misc"
)

var traceId2String = map[TraceId]string{
	1898: "enter_socket", 1897: "exit_socket", 1896: "enter_socketpair", 1895: "exit_socketpair", 1894: "enter_bind", 1893: "exit_bind", 1892: "enter_listen", 1891: "exit_listen", 1890: "enter_accept4", 1889: "exit_accept4", 1888: "enter_accept", 1887: "exit_accept", 1886: "enter_connect", 1885: "exit_connect", 1884: "enter_getsockname", 1883: "exit_getsockname", 1882: "enter_getpeername", 1881: "exit_getpeername", 1880: "enter_sendto", 1879: "exit_sendto", 1878: "enter_recvfrom", 1877: "exit_recvfrom", 1876: "enter_setsockopt", 1875: "exit_setsockopt", 1874: "enter_getsockopt", 1873: "exit_getsockopt", 1872: "enter_shutdown", 1871: "exit_shutdown", 1870: "enter_sendmsg", 1869: "exit_sendmsg", 1868: "enter_sendmmsg", 1867: "exit_sendmmsg", 1866: "enter_recvmsg", 1865: "exit_recvmsg", 1864: "enter_recvmmsg", 1863: "exit_recvmmsg", 1645: "enter_getrandom", 1644: "exit_getrandom", 1597: "enter_io_uring_register", 1596: "exit_io_uring_register", 1578: "enter_io_uring_enter", 1577: "exit_io_uring_enter", 1576: "enter_io_uring_setup", 1575: "exit_io_uring_setup", 1560: "enter_ioprio_set", 1559: "exit_ioprio_set", 1558: "enter_ioprio_get", 1557: "exit_ioprio_get", 1517: "enter_landlock_create_ruleset", 1516: "exit_landlock_create_ruleset", 1515: "enter_landlock_add_rule", 1514: "exit_landlock_add_rule", 1513: "enter_landlock_restrict_self", 1512: "exit_landlock_restrict_self", 1510: "enter_lsm_set_self_attr", 1509: "exit_lsm_set_self_attr", 1508: "enter_lsm_get_self_attr", 1507: "exit_lsm_get_self_attr", 1506: "enter_lsm_list_modules", 1505: "exit_lsm_list_modules", 1503: "enter_add_key", 1502: "exit_add_key", 1501: "enter_request_key", 1500: "exit_request_key", 1499: "enter_keyctl", 1498: "exit_keyctl", 1497: "enter_mq_open", 1496: "exit_mq_open", 1495: "enter_mq_unlink", 1494: "exit_mq_unlink", 1493: "enter_mq_timedsend", 1492: "exit_mq_timedsend", 1491: "enter_mq_timedreceive", 1490: "exit_mq_timedreceive", 1489: "enter_mq_notify", 1488: "exit_mq_notify", 1487: "enter_mq_getsetattr", 1486: "exit_mq_getsetattr", 1485: "enter_shmget", 1484: "exit_shmget", 1483: "enter_shmctl", 1482: "exit_shmctl", 1481: "enter_shmat", 1480: "exit_shmat", 1479: "enter_shmdt", 1478: "exit_shmdt", 1477: "enter_semget", 1476: "exit_semget", 1475: "enter_semctl", 1474: "exit_semctl", 1473: "enter_semtimedop", 1472: "exit_semtimedop", 1471: "enter_semop", 1470: "exit_semop", 1469: "enter_msgget", 1468: "exit_msgget", 1467: "enter_msgctl", 1466: "exit_msgctl", 1465: "enter_msgsnd", 1464: "exit_msgsnd", 1463: "enter_msgrcv", 1462: "exit_msgrcv", 1188: "enter_quotactl", 1187: "exit_quotactl", 1186: "enter_quotactl_fd", 1185: "exit_quotactl_fd", 1170: "enter_name_to_handle_at", 1169: "exit_name_to_handle_at", 1168: "enter_open_by_handle_at", 1167: "exit_open_by_handle_at", 1152: "enter_flock", 1151: "exit_flock", 1133: "enter_io_setup", 1132: "exit_io_setup", 1131: "enter_io_destroy", 1130: "exit_io_destroy", 1129: "enter_io_submit", 1128: "exit_io_submit", 1127: "enter_io_cancel", 1126: "exit_io_cancel", 1125: "enter_io_getevents", 1124: "exit_io_getevents", 1123: "enter_io_pgetevents", 1122: "exit_io_pgetevents", 1121: "enter_eventfd2", 1120: "exit_eventfd2", 1119: "enter_eventfd", 1118: "exit_eventfd", 1117: "enter_timerfd_create", 1116: "exit_timerfd_create", 1115: "enter_timerfd_settime", 1114: "exit_timerfd_settime", 1113: "enter_timerfd_gettime", 1112: "exit_timerfd_gettime", 1111: "enter_signalfd4", 1110: "exit_signalfd4", 1109: "enter_signalfd", 1108: "exit_signalfd", 1107: "enter_epoll_create1", 1106: "exit_epoll_create1", 1105: "enter_epoll_create", 1104: "exit_epoll_create", 1103: "enter_epoll_ctl", 1102: "exit_epoll_ctl", 1101: "enter_epoll_wait", 1100: "exit_epoll_wait", 1099: "enter_epoll_pwait", 1098: "exit_epoll_pwait", 1097: "enter_epoll_pwait2", 1096: "exit_epoll_pwait2", 1095: "enter_fanotify_init", 1094: "exit_fanotify_init", 1093: "enter_fanotify_mark", 1092: "exit_fanotify_mark", 1091: "enter_inotify_init1", 1090: "exit_inotify_init1", 1089: "enter_inotify_init", 1088: "exit_inotify_init", 1087: "enter_inotify_add_watch", 1086: "exit_inotify_add_watch", 1085: "enter_inotify_rm_watch", 1084: "exit_inotify_rm_watch", 1082: "enter_file_getattr", 1081: "exit_file_getattr", 1080: "enter_file_setattr", 1079: "exit_file_setattr", 1078: "enter_fsopen", 1077: "exit_fsopen", 1076: "enter_fspick", 1075: "exit_fspick", 1074: "enter_fsconfig", 1073: "exit_fsconfig", 1072: "enter_statfs", 1071: "exit_statfs", 1070: "enter_fstatfs", 1069: "exit_fstatfs", 1068: "enter_ustat", 1067: "exit_ustat", 1066: "enter_getcwd", 1065: "exit_getcwd", 1064: "enter_utimensat", 1063: "exit_utimensat", 1062: "enter_futimesat", 1061: "exit_futimesat", 1060: "enter_utimes", 1059: "exit_utimes", 1058: "enter_utime", 1057: "exit_utime", 1056: "enter_sync", 1055: "exit_sync", 1054: "enter_syncfs", 1053: "exit_syncfs", 1052: "enter_fsync", 1051: "exit_fsync", 1050: "enter_fdatasync", 1049: "exit_fdatasync", 1048: "enter_sync_file_range", 1047: "exit_sync_file_range", 1046: "enter_vmsplice", 1045: "exit_vmsplice", 1044: "enter_splice", 1043: "exit_splice", 1042: "enter_tee", 1041: "exit_tee", 1008: "enter_setxattrat", 1007: "exit_setxattrat", 1006: "enter_setxattr", 1005: "exit_setxattr", 1004: "enter_lsetxattr", 1003: "exit_lsetxattr", 1002: "enter_fsetxattr", 1001: "exit_fsetxattr", 1000: "enter_getxattrat", 999: "exit_getxattrat", 998: "enter_getxattr", 997: "exit_getxattr", 996: "enter_lgetxattr", 995: "exit_lgetxattr", 994: "enter_fgetxattr", 993: "exit_fgetxattr", 992: "enter_listxattrat", 991: "exit_listxattrat", 990: "enter_listxattr", 989: "exit_listxattr", 988: "enter_llistxattr", 987: "exit_llistxattr", 986: "enter_flistxattr", 985: "exit_flistxattr", 984: "enter_removexattrat", 983: "exit_removexattrat", 982: "enter_removexattr", 981: "exit_removexattr", 980: "enter_lremovexattr", 979: "exit_lremovexattr", 978: "enter_fremovexattr", 977: "exit_fremovexattr", 976: "enter_umount", 975: "exit_umount", 974: "enter_open_tree", 973: "exit_open_tree", 972: "enter_mount", 971: "exit_mount", 970: "enter_fsmount", 969: "exit_fsmount", 968: "enter_move_mount", 967: "exit_move_mount", 966: "enter_pivot_root", 965: "exit_pivot_root", 964: "enter_mount_setattr", 963: "exit_mount_setattr", 962: "enter_open_tree_attr", 961: "exit_open_tree_attr", 960: "enter_statmount", 959: "exit_statmount", 958: "enter_listmount", 957: "exit_listmount", 956: "enter_sysfs", 955: "exit_sysfs", 954: "enter_close_range", 953: "exit_close_range", 952: "enter_dup3", 951: "exit_dup3", 950: "enter_dup2", 949: "exit_dup2", 948: "enter_dup", 947: "exit_dup", 942: "enter_select", 941: "exit_select", 940: "enter_pselect6", 939: "exit_pselect6", 938: "enter_poll", 937: "exit_poll", 936: "enter_ppoll", 935: "exit_ppoll", 934: "enter_getdents", 933: "exit_getdents", 932: "enter_getdents64", 931: "exit_getdents64", 930: "enter_ioctl", 929: "exit_ioctl", 928: "enter_fcntl", 927: "exit_fcntl", 926: "enter_mknodat", 925: "exit_mknodat", 924: "enter_mknod", 923: "exit_mknod", 922: "enter_mkdirat", 921: "exit_mkdirat", 920: "enter_mkdir", 919: "exit_mkdir", 918: "enter_rmdir", 917: "exit_rmdir", 916: "enter_unlinkat", 915: "exit_unlinkat", 914: "enter_unlink", 913: "exit_unlink", 912: "enter_symlinkat", 911: "exit_symlinkat", 910: "enter_symlink", 909: "exit_symlink", 908: "enter_linkat", 907: "exit_linkat", 906: "enter_link", 905: "exit_link", 904: "enter_renameat2", 903: "exit_renameat2", 902: "enter_renameat", 901: "exit_renameat", 900: "enter_rename", 899: "exit_rename", 898: "enter_pipe2", 897: "exit_pipe2", 896: "enter_pipe", 895: "exit_pipe", 894: "enter_execve", 893: "exit_execve", 892: "enter_execveat", 891: "exit_execveat", 890: "enter_newstat", 889: "exit_newstat", 888: "enter_newlstat", 887: "exit_newlstat", 886: "enter_newfstatat", 885: "exit_newfstatat", 884: "enter_newfstat", 883: "exit_newfstat", 882: "enter_readlinkat", 881: "exit_readlinkat", 880: "enter_readlink", 879: "exit_readlink", 878: "enter_statx", 877: "exit_statx", 876: "enter_lseek", 875: "exit_lseek", 874: "enter_read", 873: "exit_read", 872: "enter_write", 871: "exit_write", 870: "enter_pread64", 869: "exit_pread64", 868: "enter_pwrite64", 867: "exit_pwrite64", 866: "enter_readv", 865: "exit_readv", 864: "enter_writev", 863: "exit_writev", 862: "enter_preadv", 861: "exit_preadv", 860: "enter_preadv2", 859: "exit_preadv2", 858: "enter_pwritev", 857: "exit_pwritev", 856: "enter_pwritev2", 855: "exit_pwritev2", 854: "enter_sendfile64", 853: "exit_sendfile64", 852: "enter_copy_file_range", 851: "exit_copy_file_range", 850: "enter_truncate", 849: "exit_truncate", 848: "enter_ftruncate", 847: "exit_ftruncate", 846: "enter_fallocate", 845: "exit_fallocate", 844: "enter_faccessat", 843: "exit_faccessat", 842: "enter_faccessat2", 841: "exit_faccessat2", 840: "enter_access", 839: "exit_access", 838: "enter_chdir", 837: "exit_chdir", 836: "enter_fchdir", 835: "exit_fchdir", 834: "enter_chroot", 833: "exit_chroot", 832: "enter_fchroot", 831: "exit_fchroot", 830: "enter_fchmod", 829: "exit_fchmod", 828: "enter_fchmodat2", 827: "exit_fchmodat2", 826: "enter_fchmodat", 825: "exit_fchmodat", 824: "enter_chmod", 823: "exit_chmod", 822: "enter_fchownat", 821: "exit_fchownat", 820: "enter_chown", 819: "exit_chown", 818: "enter_lchown", 817: "exit_lchown", 816: "enter_fchown", 815: "exit_fchown", 814: "enter_open", 813: "exit_open", 812: "enter_openat", 811: "exit_openat", 810: "enter_openat2", 809: "exit_openat2", 808: "enter_creat", 807: "exit_creat", 806: "enter_close", 805: "exit_close", 804: "enter_vhangup", 803: "exit_vhangup", 802: "enter_memfd_create", 801: "exit_memfd_create", 794: "enter_userfaultfd", 793: "exit_userfaultfd", 792: "enter_memfd_secret", 791: "exit_memfd_secret", 771: "enter_move_pages", 770: "exit_move_pages", 760: "enter_set_mempolicy_home_node", 759: "exit_set_mempolicy_home_node", 758: "enter_mbind", 757: "exit_mbind", 756: "enter_set_mempolicy", 755: "exit_set_mempolicy", 754: "enter_migrate_pages", 753: "exit_migrate_pages", 752: "enter_get_mempolicy", 751: "exit_get_mempolicy", 750: "enter_swapoff", 749: "exit_swapoff", 748: "enter_swapon", 747: "exit_swapon", 746: "enter_madvise", 745: "exit_madvise", 744: "enter_process_madvise", 743: "exit_process_madvise", 742: "enter_mseal", 741: "exit_mseal", 740: "enter_process_vm_readv", 739: "exit_process_vm_readv", 738: "enter_process_vm_writev", 737: "exit_process_vm_writev", 729: "enter_msync", 728: "exit_msync", 727: "enter_mremap", 726: "exit_mremap", 725: "enter_mprotect", 724: "exit_mprotect", 723: "enter_pkey_mprotect", 722: "exit_pkey_mprotect", 721: "enter_pkey_alloc", 720: "exit_pkey_alloc", 719: "enter_pkey_free", 718: "exit_pkey_free", 715: "enter_brk", 714: "exit_brk", 713: "enter_munmap", 712: "exit_munmap", 711: "enter_remap_file_pages", 710: "exit_remap_file_pages", 709: "enter_mlock", 708: "exit_mlock", 707: "enter_mlock2", 706: "exit_mlock2", 705: "enter_munlock", 704: "exit_munlock", 703: "enter_mlockall", 702: "exit_mlockall", 701: "enter_munlockall", 700: "exit_munlockall", 699: "enter_mincore", 698: "exit_mincore", 631: "enter_readahead", 630: "exit_readahead", 629: "enter_fadvise64", 628: "exit_fadvise64", 619: "enter_process_mrelease", 618: "exit_process_mrelease", 610: "enter_cachestat", 609: "exit_cachestat", 606: "enter_rseq", 605: "exit_rseq", 602: "enter_perf_event_open", 601: "exit_perf_event_open", 600: "enter_bpf", 599: "exit_bpf", 530: "enter_seccomp", 529: "exit_seccomp", 512: "enter_kexec_file_load", 511: "exit_kexec_file_load", 510: "enter_kexec_load", 509: "exit_kexec_load", 508: "enter_acct", 507: "exit_acct", 503: "enter_set_robust_list", 502: "exit_set_robust_list", 501: "enter_get_robust_list", 500: "exit_get_robust_list", 499: "enter_futex", 498: "exit_futex", 497: "enter_futex_waitv", 496: "exit_futex_waitv", 495: "enter_futex_wake", 494: "exit_futex_wake", 493: "enter_futex_wait", 492: "exit_futex_wait", 491: "enter_futex_requeue", 490: "exit_futex_requeue", 475: "enter_getitimer", 474: "exit_getitimer", 473: "enter_alarm", 472: "exit_alarm", 471: "enter_setitimer", 470: "exit_setitimer", 469: "enter_timer_create", 468: "exit_timer_create", 467: "enter_timer_gettime", 466: "exit_timer_gettime", 465: "enter_timer_getoverrun", 464: "exit_timer_getoverrun", 463: "enter_timer_settime", 462: "exit_timer_settime", 461: "enter_timer_delete", 460: "exit_timer_delete", 459: "enter_clock_settime", 458: "exit_clock_settime", 457: "enter_clock_gettime", 456: "exit_clock_gettime", 455: "enter_clock_adjtime", 454: "exit_clock_adjtime", 453: "enter_clock_getres", 452: "exit_clock_getres", 451: "enter_clock_nanosleep", 450: "exit_clock_nanosleep", 445: "enter_nanosleep", 444: "exit_nanosleep", 427: "enter_time", 426: "exit_time", 425: "enter_gettimeofday", 424: "exit_gettimeofday", 423: "enter_settimeofday", 422: "exit_settimeofday", 421: "enter_adjtimex", 420: "exit_adjtimex", 419: "enter_kcmp", 418: "exit_kcmp", 412: "enter_delete_module", 411: "exit_delete_module", 410: "enter_init_module", 409: "exit_init_module", 408: "enter_finit_module", 407: "exit_finit_module", 352: "enter_syslog", 351: "exit_syslog", 347: "enter_membarrier", 346: "exit_membarrier", 341: "enter_sched_setscheduler", 340: "exit_sched_setscheduler", 339: "enter_sched_setparam", 338: "exit_sched_setparam", 337: "enter_sched_setattr", 336: "exit_sched_setattr", 335: "enter_sched_getscheduler", 334: "exit_sched_getscheduler", 333: "enter_sched_getparam", 332: "exit_sched_getparam", 331: "enter_sched_getattr", 330: "exit_sched_getattr", 329: "enter_sched_setaffinity", 328: "exit_sched_setaffinity", 327: "enter_sched_getaffinity", 326: "exit_sched_getaffinity", 325: "enter_sched_yield", 324: "exit_sched_yield", 323: "enter_sched_get_priority_max", 322: "exit_sched_get_priority_max", 321: "enter_sched_get_priority_min", 320: "exit_sched_get_priority_min", 319: "enter_sched_rr_get_interval", 318: "exit_sched_rr_get_interval", 286: "enter_getgroups", 285: "exit_getgroups", 284: "enter_setgroups", 283: "exit_setgroups", 282: "enter_reboot", 281: "exit_reboot", 277: "enter_listns", 276: "exit_listns", 275: "enter_setns", 274: "exit_setns", 273: "enter_pidfd_open", 272: "exit_pidfd_open", 271: "enter_pidfd_getfd", 270: "exit_pidfd_getfd", 265: "enter_setpriority", 264: "exit_setpriority", 263: "enter_getpriority", 262: "exit_getpriority", 261: "enter_setregid", 260: "exit_setregid", 259: "enter_setgid", 258: "exit_setgid", 257: "enter_setreuid", 256: "exit_setreuid", 255: "enter_setuid", 254: "exit_setuid", 253: "enter_setresuid", 252: "exit_setresuid", 251: "enter_getresuid", 250: "exit_getresuid", 249: "enter_setresgid", 248: "exit_setresgid", 247: "enter_getresgid", 246: "exit_getresgid", 245: "enter_setfsuid", 244: "exit_setfsuid", 243: "enter_setfsgid", 242: "exit_setfsgid", 241: "enter_getpid", 240: "exit_getpid", 239: "enter_gettid", 238: "exit_gettid", 237: "enter_getppid", 236: "exit_getppid", 235: "enter_getuid", 234: "exit_getuid", 233: "enter_geteuid", 232: "exit_geteuid", 231: "enter_getgid", 230: "exit_getgid", 229: "enter_getegid", 228: "exit_getegid", 227: "enter_times", 226: "exit_times", 225: "enter_setpgid", 224: "exit_setpgid", 223: "enter_getpgid", 222: "exit_getpgid", 221: "enter_getpgrp", 220: "exit_getpgrp", 219: "enter_getsid", 218: "exit_getsid", 217: "enter_setsid", 216: "exit_setsid", 215: "enter_newuname", 214: "exit_newuname", 213: "enter_sethostname", 212: "exit_sethostname", 211: "enter_setdomainname", 210: "exit_setdomainname", 209: "enter_getrlimit", 208: "exit_getrlimit", 207: "enter_prlimit64", 206: "exit_prlimit64", 205: "enter_setrlimit", 204: "exit_setrlimit", 203: "enter_getrusage", 202: "exit_getrusage", 201: "enter_umask", 200: "exit_umask", 199: "enter_prctl", 198: "exit_prctl", 197: "enter_getcpu", 196: "exit_getcpu", 195: "enter_sysinfo", 194: "exit_sysinfo", 191: "enter_restart_syscall", 190: "exit_restart_syscall", 189: "enter_rt_sigprocmask", 188: "exit_rt_sigprocmask", 187: "enter_rt_sigpending", 186: "exit_rt_sigpending", 185: "enter_rt_sigtimedwait", 184: "exit_rt_sigtimedwait", 183: "enter_kill", 182: "exit_kill", 181: "enter_pidfd_send_signal", 180: "exit_pidfd_send_signal", 179: "enter_tgkill", 178: "exit_tgkill", 177: "enter_tkill", 176: "exit_tkill", 175: "enter_rt_sigqueueinfo", 174: "exit_rt_sigqueueinfo", 173: "enter_rt_tgsigqueueinfo", 172: "exit_rt_tgsigqueueinfo", 171: "enter_sigaltstack", 170: "exit_sigaltstack", 169: "enter_rt_sigaction", 168: "exit_rt_sigaction", 167: "enter_pause", 166: "exit_pause", 165: "enter_rt_sigsuspend", 164: "exit_rt_sigsuspend", 163: "enter_ptrace", 162: "exit_ptrace", 161: "enter_capget", 160: "exit_capget", 159: "enter_capset", 158: "exit_capset", 150: "enter_exit", 148: "enter_exit_group", 146: "enter_waitid", 145: "exit_waitid", 144: "enter_wait4", 143: "exit_wait4", 139: "enter_personality", 138: "exit_personality", 134: "enter_set_tid_address", 133: "exit_set_tid_address", 132: "enter_fork", 131: "exit_fork", 130: "enter_vfork", 129: "exit_vfork", 128: "enter_clone", 127: "exit_clone", 126: "enter_clone3", 125: "exit_clone3", 124: "enter_unshare", 123: "exit_unshare", 119: "enter_map_shadow_stack", 118: "exit_map_shadow_stack", 117: "enter_uretprobe", 116: "exit_uretprobe", 115: "enter_uprobe", 114: "exit_uprobe", 102: "enter_arch_prctl", 101: "exit_arch_prctl", 100: "enter_mmap", 99: "exit_mmap", 98: "enter_modify_ldt", 97: "exit_modify_ldt", 95: "enter_ioperm", 94: "exit_ioperm", 93: "enter_iopl", 92: "exit_iopl", 57: "enter_rt_sigreturn",
}

var traceId2Name = map[TraceId]string{
	1898: "socket", 1897: "socket", 1896: "socketpair", 1895: "socketpair", 1894: "bind", 1893: "bind", 1892: "listen", 1891: "listen", 1890: "accept4", 1889: "accept4", 1888: "accept", 1887: "accept", 1886: "connect", 1885: "connect", 1884: "getsockname", 1883: "getsockname", 1882: "getpeername", 1881: "getpeername", 1880: "sendto", 1879: "sendto", 1878: "recvfrom", 1877: "recvfrom", 1876: "setsockopt", 1875: "setsockopt", 1874: "getsockopt", 1873: "getsockopt", 1872: "shutdown", 1871: "shutdown", 1870: "sendmsg", 1869: "sendmsg", 1868: "sendmmsg", 1867: "sendmmsg", 1866: "recvmsg", 1865: "recvmsg", 1864: "recvmmsg", 1863: "recvmmsg", 1645: "getrandom", 1644: "getrandom", 1597: "io_uring_register", 1596: "io_uring_register", 1578: "io_uring_enter", 1577: "io_uring_enter", 1576: "io_uring_setup", 1575: "io_uring_setup", 1560: "ioprio_set", 1559: "ioprio_set", 1558: "ioprio_get", 1557: "ioprio_get", 1517: "landlock_create_ruleset", 1516: "landlock_create_ruleset", 1515: "landlock_add_rule", 1514: "landlock_add_rule", 1513: "landlock_restrict_self", 1512: "landlock_restrict_self", 1510: "lsm_set_self_attr", 1509: "lsm_set_self_attr", 1508: "lsm_get_self_attr", 1507: "lsm_get_self_attr", 1506: "lsm_list_modules", 1505: "lsm_list_modules", 1503: "add_key", 1502: "add_key", 1501: "request_key", 1500: "request_key", 1499: "keyctl", 1498: "keyctl", 1497: "mq_open", 1496: "mq_open", 1495: "mq_unlink", 1494: "mq_unlink", 1493: "mq_timedsend", 1492: "mq_timedsend", 1491: "mq_timedreceive", 1490: "mq_timedreceive", 1489: "mq_notify", 1488: "mq_notify", 1487: "mq_getsetattr", 1486: "mq_getsetattr", 1485: "shmget", 1484: "shmget", 1483: "shmctl", 1482: "shmctl", 1481: "shmat", 1480: "shmat", 1479: "shmdt", 1478: "shmdt", 1477: "semget", 1476: "semget", 1475: "semctl", 1474: "semctl", 1473: "semtimedop", 1472: "semtimedop", 1471: "semop", 1470: "semop", 1469: "msgget", 1468: "msgget", 1467: "msgctl", 1466: "msgctl", 1465: "msgsnd", 1464: "msgsnd", 1463: "msgrcv", 1462: "msgrcv", 1188: "quotactl", 1187: "quotactl", 1186: "quotactl_fd", 1185: "quotactl_fd", 1170: "name_to_handle_at", 1169: "name_to_handle_at", 1168: "open_by_handle_at", 1167: "open_by_handle_at", 1152: "flock", 1151: "flock", 1133: "io_setup", 1132: "io_setup", 1131: "io_destroy", 1130: "io_destroy", 1129: "io_submit", 1128: "io_submit", 1127: "io_cancel", 1126: "io_cancel", 1125: "io_getevents", 1124: "io_getevents", 1123: "io_pgetevents", 1122: "io_pgetevents", 1121: "eventfd2", 1120: "eventfd2", 1119: "eventfd", 1118: "eventfd", 1117: "timerfd_create", 1116: "timerfd_create", 1115: "timerfd_settime", 1114: "timerfd_settime", 1113: "timerfd_gettime", 1112: "timerfd_gettime", 1111: "signalfd4", 1110: "signalfd4", 1109: "signalfd", 1108: "signalfd", 1107: "epoll_create1", 1106: "epoll_create1", 1105: "epoll_create", 1104: "epoll_create", 1103: "epoll_ctl", 1102: "epoll_ctl", 1101: "epoll_wait", 1100: "epoll_wait", 1099: "epoll_pwait", 1098: "epoll_pwait", 1097: "epoll_pwait2", 1096: "epoll_pwait2", 1095: "fanotify_init", 1094: "fanotify_init", 1093: "fanotify_mark", 1092: "fanotify_mark", 1091: "inotify_init1", 1090: "inotify_init1", 1089: "inotify_init", 1088: "inotify_init", 1087: "inotify_add_watch", 1086: "inotify_add_watch", 1085: "inotify_rm_watch", 1084: "inotify_rm_watch", 1082: "file_getattr", 1081: "file_getattr", 1080: "file_setattr", 1079: "file_setattr", 1078: "fsopen", 1077: "fsopen", 1076: "fspick", 1075: "fspick", 1074: "fsconfig", 1073: "fsconfig", 1072: "statfs", 1071: "statfs", 1070: "fstatfs", 1069: "fstatfs", 1068: "ustat", 1067: "ustat", 1066: "getcwd", 1065: "getcwd", 1064: "utimensat", 1063: "utimensat", 1062: "futimesat", 1061: "futimesat", 1060: "utimes", 1059: "utimes", 1058: "utime", 1057: "utime", 1056: "sync", 1055: "sync", 1054: "syncfs", 1053: "syncfs", 1052: "fsync", 1051: "fsync", 1050: "fdatasync", 1049: "fdatasync", 1048: "sync_file_range", 1047: "sync_file_range", 1046: "vmsplice", 1045: "vmsplice", 1044: "splice", 1043: "splice", 1042: "tee", 1041: "tee", 1008: "setxattrat", 1007: "setxattrat", 1006: "setxattr", 1005: "setxattr", 1004: "lsetxattr", 1003: "lsetxattr", 1002: "fsetxattr", 1001: "fsetxattr", 1000: "getxattrat", 999: "getxattrat", 998: "getxattr", 997: "getxattr", 996: "lgetxattr", 995: "lgetxattr", 994: "fgetxattr", 993: "fgetxattr", 992: "listxattrat", 991: "listxattrat", 990: "listxattr", 989: "listxattr", 988: "llistxattr", 987: "llistxattr", 986: "flistxattr", 985: "flistxattr", 984: "removexattrat", 983: "removexattrat", 982: "removexattr", 981: "removexattr", 980: "lremovexattr", 979: "lremovexattr", 978: "fremovexattr", 977: "fremovexattr", 976: "umount", 975: "umount", 974: "open_tree", 973: "open_tree", 972: "mount", 971: "mount", 970: "fsmount", 969: "fsmount", 968: "move_mount", 967: "move_mount", 966: "pivot_root", 965: "pivot_root", 964: "mount_setattr", 963: "mount_setattr", 962: "open_tree_attr", 961: "open_tree_attr", 960: "statmount", 959: "statmount", 958: "listmount", 957: "listmount", 956: "sysfs", 955: "sysfs", 954: "close_range", 953: "close_range", 952: "dup3", 951: "dup3", 950: "dup2", 949: "dup2", 948: "dup", 947: "dup", 942: "select", 941: "select", 940: "pselect6", 939: "pselect6", 938: "poll", 937: "poll", 936: "ppoll", 935: "ppoll", 934: "getdents", 933: "getdents", 932: "getdents64", 931: "getdents64", 930: "ioctl", 929: "ioctl", 928: "fcntl", 927: "fcntl", 926: "mknodat", 925: "mknodat", 924: "mknod", 923: "mknod", 922: "mkdirat", 921: "mkdirat", 920: "mkdir", 919: "mkdir", 918: "rmdir", 917: "rmdir", 916: "unlinkat", 915: "unlinkat", 914: "unlink", 913: "unlink", 912: "symlinkat", 911: "symlinkat", 910: "symlink", 909: "symlink", 908: "linkat", 907: "linkat", 906: "link", 905: "link", 904: "renameat2", 903: "renameat2", 902: "renameat", 901: "renameat", 900: "rename", 899: "rename", 898: "pipe2", 897: "pipe2", 896: "pipe", 895: "pipe", 894: "execve", 893: "execve", 892: "execveat", 891: "execveat", 890: "newstat", 889: "newstat", 888: "newlstat", 887: "newlstat", 886: "newfstatat", 885: "newfstatat", 884: "newfstat", 883: "newfstat", 882: "readlinkat", 881: "readlinkat", 880: "readlink", 879: "readlink", 878: "statx", 877: "statx", 876: "lseek", 875: "lseek", 874: "read", 873: "read", 872: "write", 871: "write", 870: "pread64", 869: "pread64", 868: "pwrite64", 867: "pwrite64", 866: "readv", 865: "readv", 864: "writev", 863: "writev", 862: "preadv", 861: "preadv", 860: "preadv2", 859: "preadv2", 858: "pwritev", 857: "pwritev", 856: "pwritev2", 855: "pwritev2", 854: "sendfile64", 853: "sendfile64", 852: "copy_file_range", 851: "copy_file_range", 850: "truncate", 849: "truncate", 848: "ftruncate", 847: "ftruncate", 846: "fallocate", 845: "fallocate", 844: "faccessat", 843: "faccessat", 842: "faccessat2", 841: "faccessat2", 840: "access", 839: "access", 838: "chdir", 837: "chdir", 836: "fchdir", 835: "fchdir", 834: "chroot", 833: "chroot", 832: "fchroot", 831: "fchroot", 830: "fchmod", 829: "fchmod", 828: "fchmodat2", 827: "fchmodat2", 826: "fchmodat", 825: "fchmodat", 824: "chmod", 823: "chmod", 822: "fchownat", 821: "fchownat", 820: "chown", 819: "chown", 818: "lchown", 817: "lchown", 816: "fchown", 815: "fchown", 814: "open", 813: "open", 812: "openat", 811: "openat", 810: "openat2", 809: "openat2", 808: "creat", 807: "creat", 806: "close", 805: "close", 804: "vhangup", 803: "vhangup", 802: "memfd_create", 801: "memfd_create", 794: "userfaultfd", 793: "userfaultfd", 792: "memfd_secret", 791: "memfd_secret", 771: "move_pages", 770: "move_pages", 760: "set_mempolicy_home_node", 759: "set_mempolicy_home_node", 758: "mbind", 757: "mbind", 756: "set_mempolicy", 755: "set_mempolicy", 754: "migrate_pages", 753: "migrate_pages", 752: "get_mempolicy", 751: "get_mempolicy", 750: "swapoff", 749: "swapoff", 748: "swapon", 747: "swapon", 746: "madvise", 745: "madvise", 744: "process_madvise", 743: "process_madvise", 742: "mseal", 741: "mseal", 740: "process_vm_readv", 739: "process_vm_readv", 738: "process_vm_writev", 737: "process_vm_writev", 729: "msync", 728: "msync", 727: "mremap", 726: "mremap", 725: "mprotect", 724: "mprotect", 723: "pkey_mprotect", 722: "pkey_mprotect", 721: "pkey_alloc", 720: "pkey_alloc", 719: "pkey_free", 718: "pkey_free", 715: "brk", 714: "brk", 713: "munmap", 712: "munmap", 711: "remap_file_pages", 710: "remap_file_pages", 709: "mlock", 708: "mlock", 707: "mlock2", 706: "mlock2", 705: "munlock", 704: "munlock", 703: "mlockall", 702: "mlockall", 701: "munlockall", 700: "munlockall", 699: "mincore", 698: "mincore", 631: "readahead", 630: "readahead", 629: "fadvise64", 628: "fadvise64", 619: "process_mrelease", 618: "process_mrelease", 610: "cachestat", 609: "cachestat", 606: "rseq", 605: "rseq", 602: "perf_event_open", 601: "perf_event_open", 600: "bpf", 599: "bpf", 530: "seccomp", 529: "seccomp", 512: "kexec_file_load", 511: "kexec_file_load", 510: "kexec_load", 509: "kexec_load", 508: "acct", 507: "acct", 503: "set_robust_list", 502: "set_robust_list", 501: "get_robust_list", 500: "get_robust_list", 499: "futex", 498: "futex", 497: "futex_waitv", 496: "futex_waitv", 495: "futex_wake", 494: "futex_wake", 493: "futex_wait", 492: "futex_wait", 491: "futex_requeue", 490: "futex_requeue", 475: "getitimer", 474: "getitimer", 473: "alarm", 472: "alarm", 471: "setitimer", 470: "setitimer", 469: "timer_create", 468: "timer_create", 467: "timer_gettime", 466: "timer_gettime", 465: "timer_getoverrun", 464: "timer_getoverrun", 463: "timer_settime", 462: "timer_settime", 461: "timer_delete", 460: "timer_delete", 459: "clock_settime", 458: "clock_settime", 457: "clock_gettime", 456: "clock_gettime", 455: "clock_adjtime", 454: "clock_adjtime", 453: "clock_getres", 452: "clock_getres", 451: "clock_nanosleep", 450: "clock_nanosleep", 445: "nanosleep", 444: "nanosleep", 427: "time", 426: "time", 425: "gettimeofday", 424: "gettimeofday", 423: "settimeofday", 422: "settimeofday", 421: "adjtimex", 420: "adjtimex", 419: "kcmp", 418: "kcmp", 412: "delete_module", 411: "delete_module", 410: "init_module", 409: "init_module", 408: "finit_module", 407: "finit_module", 352: "syslog", 351: "syslog", 347: "membarrier", 346: "membarrier", 341: "sched_setscheduler", 340: "sched_setscheduler", 339: "sched_setparam", 338: "sched_setparam", 337: "sched_setattr", 336: "sched_setattr", 335: "sched_getscheduler", 334: "sched_getscheduler", 333: "sched_getparam", 332: "sched_getparam", 331: "sched_getattr", 330: "sched_getattr", 329: "sched_setaffinity", 328: "sched_setaffinity", 327: "sched_getaffinity", 326: "sched_getaffinity", 325: "sched_yield", 324: "sched_yield", 323: "sched_get_priority_max", 322: "sched_get_priority_max", 321: "sched_get_priority_min", 320: "sched_get_priority_min", 319: "sched_rr_get_interval", 318: "sched_rr_get_interval", 286: "getgroups", 285: "getgroups", 284: "setgroups", 283: "setgroups", 282: "reboot", 281: "reboot", 277: "listns", 276: "listns", 275: "setns", 274: "setns", 273: "pidfd_open", 272: "pidfd_open", 271: "pidfd_getfd", 270: "pidfd_getfd", 265: "setpriority", 264: "setpriority", 263: "getpriority", 262: "getpriority", 261: "setregid", 260: "setregid", 259: "setgid", 258: "setgid", 257: "setreuid", 256: "setreuid", 255: "setuid", 254: "setuid", 253: "setresuid", 252: "setresuid", 251: "getresuid", 250: "getresuid", 249: "setresgid", 248: "setresgid", 247: "getresgid", 246: "getresgid", 245: "setfsuid", 244: "setfsuid", 243: "setfsgid", 242: "setfsgid", 241: "getpid", 240: "getpid", 239: "gettid", 238: "gettid", 237: "getppid", 236: "getppid", 235: "getuid", 234: "getuid", 233: "geteuid", 232: "geteuid", 231: "getgid", 230: "getgid", 229: "getegid", 228: "getegid", 227: "times", 226: "times", 225: "setpgid", 224: "setpgid", 223: "getpgid", 222: "getpgid", 221: "getpgrp", 220: "getpgrp", 219: "getsid", 218: "getsid", 217: "setsid", 216: "setsid", 215: "newuname", 214: "newuname", 213: "sethostname", 212: "sethostname", 211: "setdomainname", 210: "setdomainname", 209: "getrlimit", 208: "getrlimit", 207: "prlimit64", 206: "prlimit64", 205: "setrlimit", 204: "setrlimit", 203: "getrusage", 202: "getrusage", 201: "umask", 200: "umask", 199: "prctl", 198: "prctl", 197: "getcpu", 196: "getcpu", 195: "sysinfo", 194: "sysinfo", 191: "restart_syscall", 190: "restart_syscall", 189: "rt_sigprocmask", 188: "rt_sigprocmask", 187: "rt_sigpending", 186: "rt_sigpending", 185: "rt_sigtimedwait", 184: "rt_sigtimedwait", 183: "kill", 182: "kill", 181: "pidfd_send_signal", 180: "pidfd_send_signal", 179: "tgkill", 178: "tgkill", 177: "tkill", 176: "tkill", 175: "rt_sigqueueinfo", 174: "rt_sigqueueinfo", 173: "rt_tgsigqueueinfo", 172: "rt_tgsigqueueinfo", 171: "sigaltstack", 170: "sigaltstack", 169: "rt_sigaction", 168: "rt_sigaction", 167: "pause", 166: "pause", 165: "rt_sigsuspend", 164: "rt_sigsuspend", 163: "ptrace", 162: "ptrace", 161: "capget", 160: "capget", 159: "capset", 158: "capset", 150: "exit", 148: "exit_group", 146: "waitid", 145: "waitid", 144: "wait4", 143: "wait4", 139: "personality", 138: "personality", 134: "set_tid_address", 133: "set_tid_address", 132: "fork", 131: "fork", 130: "vfork", 129: "vfork", 128: "clone", 127: "clone", 126: "clone3", 125: "clone3", 124: "unshare", 123: "unshare", 119: "map_shadow_stack", 118: "map_shadow_stack", 117: "uretprobe", 116: "uretprobe", 115: "uprobe", 114: "uprobe", 102: "arch_prctl", 101: "arch_prctl", 100: "mmap", 99: "mmap", 98: "modify_ldt", 97: "modify_ldt", 95: "ioperm", 94: "ioperm", 93: "iopl", 92: "iopl", 57: "rt_sigreturn",
}

var traceId2Family = map[TraceId]SyscallFamily{
	1898: FamilyNetwork, 1897: FamilyNetwork, 1896: FamilyNetwork, 1895: FamilyNetwork, 1894: FamilyNetwork, 1893: FamilyNetwork, 1892: FamilyNetwork, 1891: FamilyNetwork, 1890: FamilyNetwork, 1889: FamilyNetwork, 1888: FamilyNetwork, 1887: FamilyNetwork, 1886: FamilyNetwork, 1885: FamilyNetwork, 1884: FamilyNetwork, 1883: FamilyNetwork, 1882: FamilyNetwork, 1881: FamilyNetwork, 1880: FamilyNetwork, 1879: FamilyNetwork, 1878: FamilyNetwork, 1877: FamilyNetwork, 1876: FamilyNetwork, 1875: FamilyNetwork, 1874: FamilyNetwork, 1873: FamilyNetwork, 1872: FamilyNetwork, 1871: FamilyNetwork, 1870: FamilyNetwork, 1869: FamilyNetwork, 1868: FamilyNetwork, 1867: FamilyNetwork, 1866: FamilyNetwork, 1865: FamilyNetwork, 1864: FamilyNetwork, 1863: FamilyNetwork, 1645: FamilySecurity, 1644: FamilySecurity, 1597: FamilyAIO, 1596: FamilyAIO, 1578: FamilyAIO, 1577: FamilyAIO, 1576: FamilyAIO, 1575: FamilyAIO, 1560: FamilyProcess, 1559: FamilyProcess, 1558: FamilyProcess, 1557: FamilyProcess, 1517: FamilySecurity, 1516: FamilySecurity, 1515: FamilySecurity, 1514: FamilySecurity, 1513: FamilySecurity, 1512: FamilySecurity, 1510: FamilySecurity, 1509: FamilySecurity, 1508: FamilySecurity, 1507: FamilySecurity, 1506: FamilySecurity, 1505: FamilySecurity, 1503: FamilySecurity, 1502: FamilySecurity, 1501: FamilySecurity, 1500: FamilySecurity, 1499: FamilySecurity, 1498: FamilySecurity, 1497: FamilyIPC, 1496: FamilyIPC, 1495: FamilyIPC, 1494: FamilyIPC, 1493: FamilyIPC, 1492: FamilyIPC, 1491: FamilyIPC, 1490: FamilyIPC, 1489: FamilyIPC, 1488: FamilyIPC, 1487: FamilyIPC, 1486: FamilyIPC, 1485: FamilyIPC, 1484: FamilyIPC, 1483: FamilyIPC, 1482: FamilyIPC, 1481: FamilyIPC, 1480: FamilyIPC, 1479: FamilyIPC, 1478: FamilyIPC, 1477: FamilyIPC, 1476: FamilyIPC, 1475: FamilyIPC, 1474: FamilyIPC, 1473: FamilyIPC, 1472: FamilyIPC, 1471: FamilyIPC, 1470: FamilyIPC, 1469: FamilyIPC, 1468: FamilyIPC, 1467: FamilyIPC, 1466: FamilyIPC, 1465: FamilyIPC, 1464: FamilyIPC, 1463: FamilyIPC, 1462: FamilyIPC, 1188: FamilyFS, 1187: FamilyFS, 1186: FamilyFS, 1185: FamilyFS, 1170: FamilyFS, 1169: FamilyFS, 1168: FamilyFS, 1167: FamilyFS, 1152: FamilyFS, 1151: FamilyFS, 1133: FamilyAIO, 1132: FamilyAIO, 1131: FamilyAIO, 1130: FamilyAIO, 1129: FamilyAIO, 1128: FamilyAIO, 1127: FamilyAIO, 1126: FamilyAIO, 1125: FamilyAIO, 1124: FamilyAIO, 1123: FamilyAIO, 1122: FamilyAIO, 1121: FamilyIPC, 1120: FamilyIPC, 1119: FamilyIPC, 1118: FamilyIPC, 1117: FamilyIPC, 1116: FamilyIPC, 1115: FamilyIPC, 1114: FamilyIPC, 1113: FamilyIPC, 1112: FamilyIPC, 1111: FamilyIPC, 1110: FamilyIPC, 1109: FamilyIPC, 1108: FamilyIPC, 1107: FamilyPolling, 1106: FamilyPolling, 1105: FamilyPolling, 1104: FamilyPolling, 1103: FamilyPolling, 1102: FamilyPolling, 1101: FamilyPolling, 1100: FamilyPolling, 1099: FamilyPolling, 1098: FamilyPolling, 1097: FamilyPolling, 1096: FamilyPolling, 1095: FamilyIPC, 1094: FamilyIPC, 1093: FamilyIPC, 1092: FamilyIPC, 1091: FamilyIPC, 1090: FamilyIPC, 1089: FamilyIPC, 1088: FamilyIPC, 1087: FamilyIPC, 1086: FamilyIPC, 1085: FamilyIPC, 1084: FamilyIPC, 1082: FamilyFS, 1081: FamilyFS, 1080: FamilyFS, 1079: FamilyFS, 1078: FamilyFS, 1077: FamilyFS, 1076: FamilyFS, 1075: FamilyFS, 1074: FamilyFS, 1073: FamilyFS, 1072: FamilyFS, 1071: FamilyFS, 1070: FamilyFS, 1069: FamilyFS, 1068: FamilyFS, 1067: FamilyFS, 1066: FamilyFS, 1065: FamilyFS, 1064: FamilyFS, 1063: FamilyFS, 1062: FamilyFS, 1061: FamilyFS, 1060: FamilyFS, 1059: FamilyFS, 1058: FamilyFS, 1057: FamilyFS, 1056: FamilyFS, 1055: FamilyFS, 1054: FamilyFS, 1053: FamilyFS, 1052: FamilyFS, 1051: FamilyFS, 1050: FamilyFS, 1049: FamilyFS, 1048: FamilyFS, 1047: FamilyFS, 1046: FamilyNetwork, 1045: FamilyNetwork, 1044: FamilyNetwork, 1043: FamilyNetwork, 1042: FamilyNetwork, 1041: FamilyNetwork, 1008: FamilyFS, 1007: FamilyFS, 1006: FamilyFS, 1005: FamilyFS, 1004: FamilyFS, 1003: FamilyFS, 1002: FamilyFS, 1001: FamilyFS, 1000: FamilyFS, 999: FamilyFS, 998: FamilyFS, 997: FamilyFS, 996: FamilyFS, 995: FamilyFS, 994: FamilyFS, 993: FamilyFS, 992: FamilyFS, 991: FamilyFS, 990: FamilyFS, 989: FamilyFS, 988: FamilyFS, 987: FamilyFS, 986: FamilyFS, 985: FamilyFS, 984: FamilyFS, 983: FamilyFS, 982: FamilyFS, 981: FamilyFS, 980: FamilyFS, 979: FamilyFS, 978: FamilyFS, 977: FamilyFS, 976: FamilyFS, 975: FamilyFS, 974: FamilyFS, 973: FamilyFS, 972: FamilyFS, 971: FamilyFS, 970: FamilyFS, 969: FamilyFS, 968: FamilyFS, 967: FamilyFS, 966: FamilyProcess, 965: FamilyProcess, 964: FamilyFS, 963: FamilyFS, 962: FamilyFS, 961: FamilyFS, 960: FamilyFS, 959: FamilyFS, 958: FamilyFS, 957: FamilyFS, 956: FamilyMisc, 955: FamilyMisc, 954: FamilyFS, 953: FamilyFS, 952: FamilyFS, 951: FamilyFS, 950: FamilyFS, 949: FamilyFS, 948: FamilyFS, 947: FamilyFS, 942: FamilyPolling, 941: FamilyPolling, 940: FamilyPolling, 939: FamilyPolling, 938: FamilyPolling, 937: FamilyPolling, 936: FamilyPolling, 935: FamilyPolling, 934: FamilyFS, 933: FamilyFS, 932: FamilyFS, 931: FamilyFS, 930: FamilyFS, 929: FamilyFS, 928: FamilyFS, 927: FamilyFS, 926: FamilyFS, 925: FamilyFS, 924: FamilyFS, 923: FamilyFS, 922: FamilyFS, 921: FamilyFS, 920: FamilyFS, 919: FamilyFS, 918: FamilyFS, 917: FamilyFS, 916: FamilyFS, 915: FamilyFS, 914: FamilyFS, 913: FamilyFS, 912: FamilyFS, 911: FamilyFS, 910: FamilyFS, 909: FamilyFS, 908: FamilyFS, 907: FamilyFS, 906: FamilyFS, 905: FamilyFS, 904: FamilyFS, 903: FamilyFS, 902: FamilyFS, 901: FamilyFS, 900: FamilyFS, 899: FamilyFS, 898: FamilyIPC, 897: FamilyIPC, 896: FamilyIPC, 895: FamilyIPC, 894: FamilyProcess, 893: FamilyProcess, 892: FamilyProcess, 891: FamilyProcess, 890: FamilyFS, 889: FamilyFS, 888: FamilyFS, 887: FamilyFS, 886: FamilyFS, 885: FamilyFS, 884: FamilyFS, 883: FamilyFS, 882: FamilyFS, 881: FamilyFS, 880: FamilyFS, 879: FamilyFS, 878: FamilyFS, 877: FamilyFS, 876: FamilyFS, 875: FamilyFS, 874: FamilyFS, 873: FamilyFS, 872: FamilyFS, 871: FamilyFS, 870: FamilyFS, 869: FamilyFS, 868: FamilyFS, 867: FamilyFS, 866: FamilyFS, 865: FamilyFS, 864: FamilyFS, 863: FamilyFS, 862: FamilyFS, 861: FamilyFS, 860: FamilyFS, 859: FamilyFS, 858: FamilyFS, 857: FamilyFS, 856: FamilyFS, 855: FamilyFS, 854: FamilyNetwork, 853: FamilyNetwork, 852: FamilyFS, 851: FamilyFS, 850: FamilyFS, 849: FamilyFS, 848: FamilyFS, 847: FamilyFS, 846: FamilyFS, 845: FamilyFS, 844: FamilyFS, 843: FamilyFS, 842: FamilyFS, 841: FamilyFS, 840: FamilyFS, 839: FamilyFS, 838: FamilyFS, 837: FamilyFS, 836: FamilyFS, 835: FamilyFS, 834: FamilyFS, 833: FamilyFS, 832: FamilyFS, 831: FamilyFS, 830: FamilyFS, 829: FamilyFS, 828: FamilyFS, 827: FamilyFS, 826: FamilyFS, 825: FamilyFS, 824: FamilyFS, 823: FamilyFS, 822: FamilyFS, 821: FamilyFS, 820: FamilyFS, 819: FamilyFS, 818: FamilyFS, 817: FamilyFS, 816: FamilyFS, 815: FamilyFS, 814: FamilyFS, 813: FamilyFS, 812: FamilyFS, 811: FamilyFS, 810: FamilyFS, 809: FamilyFS, 808: FamilyFS, 807: FamilyFS, 806: FamilyFS, 805: FamilyFS, 804: FamilyProcess, 803: FamilyProcess, 802: FamilyIPC, 801: FamilyIPC, 794: FamilyIPC, 793: FamilyIPC, 792: FamilyIPC, 791: FamilyIPC, 771: FamilyMemory, 770: FamilyMemory, 760: FamilyMemory, 759: FamilyMemory, 758: FamilyMemory, 757: FamilyMemory, 756: FamilyMemory, 755: FamilyMemory, 754: FamilyMemory, 753: FamilyMemory, 752: FamilyMemory, 751: FamilyMemory, 750: FamilyFS, 749: FamilyFS, 748: FamilyFS, 747: FamilyFS, 746: FamilyMemory, 745: FamilyMemory, 744: FamilyMemory, 743: FamilyMemory, 742: FamilyMemory, 741: FamilyMemory, 740: FamilyMemory, 739: FamilyMemory, 738: FamilyMemory, 737: FamilyMemory, 729: FamilyFS, 728: FamilyFS, 727: FamilyMemory, 726: FamilyMemory, 725: FamilyMemory, 724: FamilyMemory, 723: FamilyMemory, 722: FamilyMemory, 721: FamilyMemory, 720: FamilyMemory, 719: FamilyMemory, 718: FamilyMemory, 715: FamilyMemory, 714: FamilyMemory, 713: FamilyMemory, 712: FamilyMemory, 711: FamilyMemory, 710: FamilyMemory, 709: FamilyMemory, 708: FamilyMemory, 707: FamilyMemory, 706: FamilyMemory, 705: FamilyMemory, 704: FamilyMemory, 703: FamilyMemory, 702: FamilyMemory, 701: FamilyMemory, 700: FamilyMemory, 699: FamilyMemory, 698: FamilyMemory, 631: FamilyFS, 630: FamilyFS, 629: FamilyFS, 628: FamilyFS, 619: FamilyMemory, 618: FamilyMemory, 610: FamilyFS, 609: FamilyFS, 606: FamilyMisc, 605: FamilyMisc, 602: FamilySecurity, 601: FamilySecurity, 600: FamilySecurity, 599: FamilySecurity, 530: FamilySecurity, 529: FamilySecurity, 512: FamilySecurity, 511: FamilySecurity, 510: FamilySecurity, 509: FamilySecurity, 508: FamilyMisc, 507: FamilyMisc, 503: FamilyMisc, 502: FamilyMisc, 501: FamilyMisc, 500: FamilyMisc, 499: FamilyIPC, 498: FamilyIPC, 497: FamilyIPC, 496: FamilyIPC, 495: FamilyIPC, 494: FamilyIPC, 493: FamilyIPC, 492: FamilyIPC, 491: FamilyIPC, 490: FamilyIPC, 475: FamilyTime, 474: FamilyTime, 473: FamilyTime, 472: FamilyTime, 471: FamilyTime, 470: FamilyTime, 469: FamilyTime, 468: FamilyTime, 467: FamilyTime, 466: FamilyTime, 465: FamilyTime, 464: FamilyTime, 463: FamilyTime, 462: FamilyTime, 461: FamilyTime, 460: FamilyTime, 459: FamilyTime, 458: FamilyTime, 457: FamilyTime, 456: FamilyTime, 455: FamilyTime, 454: FamilyTime, 453: FamilyTime, 452: FamilyTime, 451: FamilyTime, 450: FamilyTime, 445: FamilyTime, 444: FamilyTime, 427: FamilyTime, 426: FamilyTime, 425: FamilyTime, 424: FamilyTime, 423: FamilyTime, 422: FamilyTime, 421: FamilyTime, 420: FamilyTime, 419: FamilyProcess, 418: FamilyProcess, 412: FamilySecurity, 411: FamilySecurity, 410: FamilySecurity, 409: FamilySecurity, 408: FamilySecurity, 407: FamilySecurity, 352: FamilyMisc, 351: FamilyMisc, 347: FamilyMemory, 346: FamilyMemory, 341: FamilySched, 340: FamilySched, 339: FamilySched, 338: FamilySched, 337: FamilySched, 336: FamilySched, 335: FamilySched, 334: FamilySched, 333: FamilySched, 332: FamilySched, 331: FamilySched, 330: FamilySched, 329: FamilySched, 328: FamilySched, 327: FamilySched, 326: FamilySched, 325: FamilySched, 324: FamilySched, 323: FamilySched, 322: FamilySched, 321: FamilySched, 320: FamilySched, 319: FamilySched, 318: FamilySched, 286: FamilyProcess, 285: FamilyProcess, 284: FamilyProcess, 283: FamilyProcess, 282: FamilyProcess, 281: FamilyProcess, 277: FamilyFS, 276: FamilyFS, 275: FamilyProcess, 274: FamilyProcess, 273: FamilyIPC, 272: FamilyIPC, 271: FamilyIPC, 270: FamilyIPC, 265: FamilyProcess, 264: FamilyProcess, 263: FamilyProcess, 262: FamilyProcess, 261: FamilyProcess, 260: FamilyProcess, 259: FamilyProcess, 258: FamilyProcess, 257: FamilyProcess, 256: FamilyProcess, 255: FamilyProcess, 254: FamilyProcess, 253: FamilyProcess, 252: FamilyProcess, 251: FamilyProcess, 250: FamilyProcess, 249: FamilyProcess, 248: FamilyProcess, 247: FamilyProcess, 246: FamilyProcess, 245: FamilyProcess, 244: FamilyProcess, 243: FamilyProcess, 242: FamilyProcess, 241: FamilyProcess, 240: FamilyProcess, 239: FamilyProcess, 238: FamilyProcess, 237: FamilyProcess, 236: FamilyProcess, 235: FamilyProcess, 234: FamilyProcess, 233: FamilyProcess, 232: FamilyProcess, 231: FamilyProcess, 230: FamilyProcess, 229: FamilyProcess, 228: FamilyProcess, 227: FamilyTime, 226: FamilyTime, 225: FamilyProcess, 224: FamilyProcess, 223: FamilyProcess, 222: FamilyProcess, 221: FamilyProcess, 220: FamilyProcess, 219: FamilyProcess, 218: FamilyProcess, 217: FamilyProcess, 216: FamilyProcess, 215: FamilyMisc, 214: FamilyMisc, 213: FamilyMisc, 212: FamilyMisc, 211: FamilyMisc, 210: FamilyMisc, 209: FamilyProcess, 208: FamilyProcess, 207: FamilyProcess, 206: FamilyProcess, 205: FamilyProcess, 204: FamilyProcess, 203: FamilyProcess, 202: FamilyProcess, 201: FamilyProcess, 200: FamilyProcess, 199: FamilyProcess, 198: FamilyProcess, 197: FamilyMisc, 196: FamilyMisc, 195: FamilyMisc, 194: FamilyMisc, 191: FamilyProcess, 190: FamilyProcess, 189: FamilySignals, 188: FamilySignals, 187: FamilySignals, 186: FamilySignals, 185: FamilySignals, 184: FamilySignals, 183: FamilySignals, 182: FamilySignals, 181: FamilyIPC, 180: FamilyIPC, 179: FamilySignals, 178: FamilySignals, 177: FamilySignals, 176: FamilySignals, 175: FamilySignals, 174: FamilySignals, 173: FamilySignals, 172: FamilySignals, 171: FamilySignals, 170: FamilySignals, 169: FamilySignals, 168: FamilySignals, 167: FamilySignals, 166: FamilySignals, 165: FamilySignals, 164: FamilySignals, 163: FamilySecurity, 162: FamilySecurity, 161: FamilySecurity, 160: FamilySecurity, 159: FamilySecurity, 158: FamilySecurity, 150: FamilyProcess, 148: FamilyProcess, 146: FamilyProcess, 145: FamilyProcess, 144: FamilyProcess, 143: FamilyProcess, 139: FamilyProcess, 138: FamilyProcess, 134: FamilyProcess, 133: FamilyProcess, 132: FamilyProcess, 131: FamilyProcess, 130: FamilyProcess, 129: FamilyProcess, 128: FamilyProcess, 127: FamilyProcess, 126: FamilyProcess, 125: FamilyProcess, 124: FamilyProcess, 123: FamilyProcess, 119: FamilyMemory, 118: FamilyMemory, 117: FamilyMisc, 116: FamilyMisc, 115: FamilyMisc, 114: FamilyMisc, 102: FamilyProcess, 101: FamilyProcess, 100: FamilyMemory, 99: FamilyMemory, 98: FamilyMisc, 97: FamilyMisc, 95: FamilyMisc, 94: FamilyMisc, 93: FamilyMisc, 92: FamilyMisc, 57: FamilySignals,
}

var noReturnTraceIds = map[TraceId]bool{
	150: true,
	148: true,
	57:  true,
}

func (s TraceId) String() string {
	str, ok := traceId2String[s]
	if !ok {
		return fmt.Sprintf("unknown_trace_id_%d", s)
	}
	return str
}

func (s TraceId) Name() string {
	str, ok := traceId2Name[s]
	if !ok {
		return fmt.Sprintf("unknown_trace_id_%d", s)
	}
	return str
}

// Family returns the broad syscall family for this tracepoint.
func (s TraceId) Family() SyscallFamily {
	family, ok := traceId2Family[s]
	if !ok {
		return FamilyMisc
	}
	return family
}

// NoReturn reports whether this is the sys_enter tracepoint of a syscall
// that never returns to its caller (exit, exit_group, rt_sigreturn), whose
// sys_exit tracepoint therefore never fires.
func (s TraceId) NoReturn() bool {
	return noReturnTraceIds[s]
}

const MAX_FILENAME_LENGTH = 256
const MAX_PROGNAME_LENGTH = 16
const ENTER_OPEN_EVENT = 1
const EXIT_OPEN_EVENT = 2
const ENTER_NULL_EVENT = 3
const EXIT_NULL_EVENT = 4
const ENTER_FD_EVENT = 5
const EXIT_FD_EVENT = 6
const ENTER_RET_EVENT = 7
const EXIT_RET_EVENT = 8
const ENTER_NAME_EVENT = 9
const EXIT_NAME_EVENT = 10
const ENTER_PATH_EVENT = 11
const EXIT_PATH_EVENT = 12
const ENTER_FCNTL_EVENT = 13
const EXIT_FCNTL_EVENT = 14
const ENTER_DUP3_EVENT = 15
const EXIT_DUP3_EVENT = 16
const ENTER_OPEN_BY_HANDLE_AT_EVENT = 17
const EXIT_OPEN_BY_HANDLE_AT_EVENT = 18
const ENTER_SOCKET_EVENT = 19
const EXIT_SOCKET_EVENT = 20
const ENTER_SOCKETPAIR_EVENT = 21
const EXIT_SOCKETPAIR_EVENT = 22
const ENTER_ACCEPT_EVENT = 23
const EXIT_ACCEPT_EVENT = 24
const ENTER_PIPE_EVENT = 25
const EXIT_PIPE_EVENT = 26
const ENTER_EVENTFD_EVENT = 27
const EXIT_EVENTFD_EVENT = 28
const ENTER_EPOLL_CTL_EVENT = 29
const EXIT_EPOLL_CTL_EVENT = 30
const ENTER_POLL_EVENT = 31
const EXIT_POLL_EVENT = 32
const ENTER_MEM_EVENT = 33
const EXIT_MEM_EVENT = 34
const ENTER_SLEEP_EVENT = 35
const EXIT_SLEEP_EVENT = 36
const ENTER_TWO_FD_EVENT = 37
const EXIT_TWO_FD_EVENT = 38
const ENTER_KEYCTL_EVENT = 39
const EXIT_KEYCTL_EVENT = 40
const ENTER_PTRACE_EVENT = 41
const EXIT_PTRACE_EVENT = 42
const ENTER_PERF_OPEN_EVENT = 43
const EXIT_PERF_OPEN_EVENT = 44
const ENTER_EXEC_EVENT = 45
const EXIT_EXEC_EVENT = 46
const PROCESS_EXEC_EVENT = 47
const OPEN_NAME_FIXUP_EVENT = 48
const PROCESS_EXIT_EVENT = 49
const ENTER_MMAP_EVENT = 50
const EXIT_MMAP_EVENT = 51
const ENTER_BPF_EVENT = 52
const EXIT_BPF_EVENT = 53
const ENTER_FD_PATH_EVENT = 54
const EXIT_FD_PATH_EVENT = 55
const ENTER_FD_SIZE_EVENT = 56
const EXIT_FD_SIZE_EVENT = 57
const ENTER_TWO_FD_NAMES_EVENT = 58
const EXIT_TWO_FD_NAMES_EVENT = 59
const ENTER_EVENTFD_NAME_EVENT = 60
const EXIT_EVENTFD_NAME_EVENT = 61
const TASK_NEWTASK_EVENT = 62
const TASK_RENAME_EVENT = 63
const SYSCALL_RESTART_EVENT = 64
const FILE_HANDLE_EVENT = 65
const ENTER_FD_NAME_EVENT = 66
const RING_FDS_EVENT = 67
const TCP_STATE_EVENT = 68
const EXEC_ARGV_EVENT = 69
const PROCESS_ARGV_EVENT = 70
const SOCK_ADDR_EVENT = 71
const SIGNAL_EVENT = 72
const RW_AGGREGATE_EVENT = 73
const STACK_EVENT = 74
const STACK_INLINE_EVENT = 75
const JAVA_MARK_EVENT = 76
const TCP_SEQ_EVENT = 77
const MMSG_EVENT = 78
const ACTIVATION_EVENT = 79
const REFUSAL_EVENT = 80
const LONG_NAME_FIXUP_EVENT = 81
const STACK_COPY_EVENT = 82
const LANG_STACK_EVENT = 83
const BASH_STACK_EVENT = 84
const LANG_CODE_EVENT = 85
const LANG_TABLE_EVENT = 86
const LANG_EXE_EVENT = 87
const UNCLASSIFIED = 0
const READ_CLASSIFIED = 1
const WRITE_CLASSIFIED = 2
const TRANSFER_CLASSIFIED = 3
const PATH_READ_OK = 0
const PATH_READ_NULL = 1
const PATH_READ_FAILED = 2
const PATH_READ_CUT = 3
const PATH_TARGET_REQUIRED = 0
const PATH_TARGET_SKIPPED = 1
const PATH_TARGET_UNKNOWN = 2
const IOR_UTIME_OMIT = 1073741822
const OPEN_EVENT_SCHEMA_VERSION = 3
const FD_SIZE_EVENT_SCHEMA_VERSION = 1
const FD_EVENT_SCHEMA_VERSION = 1
const PATH_EVENT_SCHEMA_VERSION = 4
const NAME_EVENT_SCHEMA_VERSION = 2
const EVENTFD_NAME_EVENT_SCHEMA_VERSION = 2
const EVENTFD_EVENT_SCHEMA_VERSION = 2
const ACCEPT_EVENT_SCHEMA_VERSION = 1
const TWO_FD_EVENT_PRE_KCMP_OWNER_SCHEMA_VERSION = 2
const TWO_FD_EVENT_SCHEMA_VERSION = 3
const FD_PATH_EVENT_SCHEMA_VERSION = 1
const POLL_EVENT_SCHEMA_VERSION = 1
const EXEC_EVENT_SCHEMA_VERSION = 1
const POLL_TIMEOUT_INFINITE_NS = -1
const POLL_TIMEOUT_UNKNOWN_NS = -2
const OPEN_NAME_FIXUP_SLOT_FIRST = 0
const OPEN_NAME_FIXUP_SLOT_SECOND = 1
const MAX_PATH_LENGTH = 4096
const IOR_MAX_HANDLE_SZ = 128
const FILE_HANDLE_NONE = 0
const FILE_HANDLE_OK = 1
const FILE_HANDLE_NULL = 2
const FILE_HANDLE_READ_FAILED = 3
const FILE_HANDLE_TOO_LARGE = 4
const IOR_REGISTER_RING_FDS = 20
const IOR_UNREGISTER_RING_FDS = 21
const IOR_RING_FDS_MAX = 16
const IOR_RING_FD_UPDATE_SIZE = 16
const IOR_RING_FDS_BYTES = 256
const RING_FDS_OK = 1
const RING_FDS_READ_FAILED = 2
const RING_FDS_TOO_MANY = 3
const IOR_FD_NAME_LENGTH = 68
const RESTART_PHASE_HANDLER = 1
const RESTART_PHASE_RESUME = 2
const TCP_STATE_SNAPSHOT = 0
const TCP_STATE_FINAL = 256
const TCP_STATE_INITIAL_CLIENT = 257
const TCP_STATE_INITIAL_SERVER = 258
const TCP_SEQ_OK = 0
const TCP_SEQ_TORN = 1
const TCP_ADDR_LEN = 16
const TCP_STATE_EVENT_SCHEMA_VERSION = 4
const MAX_ARGV_LENGTH = 1024
const SOCK_ADDR_PATH_NONE = 0
const SOCK_ADDR_PATH_NAMED = 1
const SOCK_ADDR_PATH_ABSTRACT = 2
const SOCK_ADDR_PATH_LENGTH = 108
const SIGNAL_SCOPE_SENDER = 1
const SIGNAL_SCOPE_TARGET = 2
const SIGNAL_SCOPE_USER = 4
const IORMESH_STACK_DEPTH = 64
const IORMESH_STACK_COPY = 8192
const IORMESH_LANG_NAME = 128
const IORMESH_LANG_FILE = 256
const IORMESH_LANG_TABLE = 4096
const IORMESH_LANG_TABLES = 4
const IORMESH_BASH_FRAMES = 16
const IORMESH_BASH_FUNC = 64
const IORMESH_BASH_FILE = 192
const IORMESH_BASH_LINE = 16
const IORMESH_BASH_FUNCS = 1024
const IORMESH_BASH_FILES = 3072
const IORMESH_BASH_LINES = 256
const MMSG_BYTES_PARTIAL = 1
const SYS_ENTER_SOCKET TraceId = 1898
const SYS_EXIT_SOCKET TraceId = 1897
const SYS_ENTER_SOCKETPAIR TraceId = 1896
const SYS_EXIT_SOCKETPAIR TraceId = 1895
const SYS_ENTER_BIND TraceId = 1894
const SYS_EXIT_BIND TraceId = 1893
const SYS_ENTER_LISTEN TraceId = 1892
const SYS_EXIT_LISTEN TraceId = 1891
const SYS_ENTER_ACCEPT4 TraceId = 1890
const SYS_EXIT_ACCEPT4 TraceId = 1889
const SYS_ENTER_ACCEPT TraceId = 1888
const SYS_EXIT_ACCEPT TraceId = 1887
const SYS_ENTER_CONNECT TraceId = 1886
const SYS_EXIT_CONNECT TraceId = 1885
const SYS_ENTER_GETSOCKNAME TraceId = 1884
const SYS_EXIT_GETSOCKNAME TraceId = 1883
const SYS_ENTER_GETPEERNAME TraceId = 1882
const SYS_EXIT_GETPEERNAME TraceId = 1881
const SYS_ENTER_SENDTO TraceId = 1880
const SYS_EXIT_SENDTO TraceId = 1879
const SYS_ENTER_RECVFROM TraceId = 1878
const SYS_EXIT_RECVFROM TraceId = 1877
const SYS_ENTER_SETSOCKOPT TraceId = 1876
const SYS_EXIT_SETSOCKOPT TraceId = 1875
const SYS_ENTER_GETSOCKOPT TraceId = 1874
const SYS_EXIT_GETSOCKOPT TraceId = 1873
const SYS_ENTER_SHUTDOWN TraceId = 1872
const SYS_EXIT_SHUTDOWN TraceId = 1871
const SYS_ENTER_SENDMSG TraceId = 1870
const SYS_EXIT_SENDMSG TraceId = 1869
const SYS_ENTER_SENDMMSG TraceId = 1868
const SYS_EXIT_SENDMMSG TraceId = 1867
const SYS_ENTER_RECVMSG TraceId = 1866
const SYS_EXIT_RECVMSG TraceId = 1865
const SYS_ENTER_RECVMMSG TraceId = 1864
const SYS_EXIT_RECVMMSG TraceId = 1863
const SYS_ENTER_GETRANDOM TraceId = 1645
const SYS_EXIT_GETRANDOM TraceId = 1644
const SYS_ENTER_IO_URING_REGISTER TraceId = 1597
const SYS_EXIT_IO_URING_REGISTER TraceId = 1596
const SYS_ENTER_IO_URING_ENTER TraceId = 1578
const SYS_EXIT_IO_URING_ENTER TraceId = 1577
const SYS_ENTER_IO_URING_SETUP TraceId = 1576
const SYS_EXIT_IO_URING_SETUP TraceId = 1575
const SYS_ENTER_IOPRIO_SET TraceId = 1560
const SYS_EXIT_IOPRIO_SET TraceId = 1559
const SYS_ENTER_IOPRIO_GET TraceId = 1558
const SYS_EXIT_IOPRIO_GET TraceId = 1557
const SYS_ENTER_LANDLOCK_CREATE_RULESET TraceId = 1517
const SYS_EXIT_LANDLOCK_CREATE_RULESET TraceId = 1516
const SYS_ENTER_LANDLOCK_ADD_RULE TraceId = 1515
const SYS_EXIT_LANDLOCK_ADD_RULE TraceId = 1514
const SYS_ENTER_LANDLOCK_RESTRICT_SELF TraceId = 1513
const SYS_EXIT_LANDLOCK_RESTRICT_SELF TraceId = 1512
const SYS_ENTER_LSM_SET_SELF_ATTR TraceId = 1510
const SYS_EXIT_LSM_SET_SELF_ATTR TraceId = 1509
const SYS_ENTER_LSM_GET_SELF_ATTR TraceId = 1508
const SYS_EXIT_LSM_GET_SELF_ATTR TraceId = 1507
const SYS_ENTER_LSM_LIST_MODULES TraceId = 1506
const SYS_EXIT_LSM_LIST_MODULES TraceId = 1505
const SYS_ENTER_ADD_KEY TraceId = 1503
const SYS_EXIT_ADD_KEY TraceId = 1502
const SYS_ENTER_REQUEST_KEY TraceId = 1501
const SYS_EXIT_REQUEST_KEY TraceId = 1500
const SYS_ENTER_KEYCTL TraceId = 1499
const SYS_EXIT_KEYCTL TraceId = 1498
const SYS_ENTER_MQ_OPEN TraceId = 1497
const SYS_EXIT_MQ_OPEN TraceId = 1496
const SYS_ENTER_MQ_UNLINK TraceId = 1495
const SYS_EXIT_MQ_UNLINK TraceId = 1494
const SYS_ENTER_MQ_TIMEDSEND TraceId = 1493
const SYS_EXIT_MQ_TIMEDSEND TraceId = 1492
const SYS_ENTER_MQ_TIMEDRECEIVE TraceId = 1491
const SYS_EXIT_MQ_TIMEDRECEIVE TraceId = 1490
const SYS_ENTER_MQ_NOTIFY TraceId = 1489
const SYS_EXIT_MQ_NOTIFY TraceId = 1488
const SYS_ENTER_MQ_GETSETATTR TraceId = 1487
const SYS_EXIT_MQ_GETSETATTR TraceId = 1486
const SYS_ENTER_SHMGET TraceId = 1485
const SYS_EXIT_SHMGET TraceId = 1484
const SYS_ENTER_SHMCTL TraceId = 1483
const SYS_EXIT_SHMCTL TraceId = 1482
const SYS_ENTER_SHMAT TraceId = 1481
const SYS_EXIT_SHMAT TraceId = 1480
const SYS_ENTER_SHMDT TraceId = 1479
const SYS_EXIT_SHMDT TraceId = 1478
const SYS_ENTER_SEMGET TraceId = 1477
const SYS_EXIT_SEMGET TraceId = 1476
const SYS_ENTER_SEMCTL TraceId = 1475
const SYS_EXIT_SEMCTL TraceId = 1474
const SYS_ENTER_SEMTIMEDOP TraceId = 1473
const SYS_EXIT_SEMTIMEDOP TraceId = 1472
const SYS_ENTER_SEMOP TraceId = 1471
const SYS_EXIT_SEMOP TraceId = 1470
const SYS_ENTER_MSGGET TraceId = 1469
const SYS_EXIT_MSGGET TraceId = 1468
const SYS_ENTER_MSGCTL TraceId = 1467
const SYS_EXIT_MSGCTL TraceId = 1466
const SYS_ENTER_MSGSND TraceId = 1465
const SYS_EXIT_MSGSND TraceId = 1464
const SYS_ENTER_MSGRCV TraceId = 1463
const SYS_EXIT_MSGRCV TraceId = 1462
const SYS_ENTER_QUOTACTL TraceId = 1188
const SYS_EXIT_QUOTACTL TraceId = 1187
const SYS_ENTER_QUOTACTL_FD TraceId = 1186
const SYS_EXIT_QUOTACTL_FD TraceId = 1185
const SYS_ENTER_NAME_TO_HANDLE_AT TraceId = 1170
const SYS_EXIT_NAME_TO_HANDLE_AT TraceId = 1169
const SYS_ENTER_OPEN_BY_HANDLE_AT TraceId = 1168
const SYS_EXIT_OPEN_BY_HANDLE_AT TraceId = 1167
const SYS_ENTER_FLOCK TraceId = 1152
const SYS_EXIT_FLOCK TraceId = 1151
const SYS_ENTER_IO_SETUP TraceId = 1133
const SYS_EXIT_IO_SETUP TraceId = 1132
const SYS_ENTER_IO_DESTROY TraceId = 1131
const SYS_EXIT_IO_DESTROY TraceId = 1130
const SYS_ENTER_IO_SUBMIT TraceId = 1129
const SYS_EXIT_IO_SUBMIT TraceId = 1128
const SYS_ENTER_IO_CANCEL TraceId = 1127
const SYS_EXIT_IO_CANCEL TraceId = 1126
const SYS_ENTER_IO_GETEVENTS TraceId = 1125
const SYS_EXIT_IO_GETEVENTS TraceId = 1124
const SYS_ENTER_IO_PGETEVENTS TraceId = 1123
const SYS_EXIT_IO_PGETEVENTS TraceId = 1122
const SYS_ENTER_EVENTFD2 TraceId = 1121
const SYS_EXIT_EVENTFD2 TraceId = 1120
const SYS_ENTER_EVENTFD TraceId = 1119
const SYS_EXIT_EVENTFD TraceId = 1118
const SYS_ENTER_TIMERFD_CREATE TraceId = 1117
const SYS_EXIT_TIMERFD_CREATE TraceId = 1116
const SYS_ENTER_TIMERFD_SETTIME TraceId = 1115
const SYS_EXIT_TIMERFD_SETTIME TraceId = 1114
const SYS_ENTER_TIMERFD_GETTIME TraceId = 1113
const SYS_EXIT_TIMERFD_GETTIME TraceId = 1112
const SYS_ENTER_SIGNALFD4 TraceId = 1111
const SYS_EXIT_SIGNALFD4 TraceId = 1110
const SYS_ENTER_SIGNALFD TraceId = 1109
const SYS_EXIT_SIGNALFD TraceId = 1108
const SYS_ENTER_EPOLL_CREATE1 TraceId = 1107
const SYS_EXIT_EPOLL_CREATE1 TraceId = 1106
const SYS_ENTER_EPOLL_CREATE TraceId = 1105
const SYS_EXIT_EPOLL_CREATE TraceId = 1104
const SYS_ENTER_EPOLL_CTL TraceId = 1103
const SYS_EXIT_EPOLL_CTL TraceId = 1102
const SYS_ENTER_EPOLL_WAIT TraceId = 1101
const SYS_EXIT_EPOLL_WAIT TraceId = 1100
const SYS_ENTER_EPOLL_PWAIT TraceId = 1099
const SYS_EXIT_EPOLL_PWAIT TraceId = 1098
const SYS_ENTER_EPOLL_PWAIT2 TraceId = 1097
const SYS_EXIT_EPOLL_PWAIT2 TraceId = 1096
const SYS_ENTER_FANOTIFY_INIT TraceId = 1095
const SYS_EXIT_FANOTIFY_INIT TraceId = 1094
const SYS_ENTER_FANOTIFY_MARK TraceId = 1093
const SYS_EXIT_FANOTIFY_MARK TraceId = 1092
const SYS_ENTER_INOTIFY_INIT1 TraceId = 1091
const SYS_EXIT_INOTIFY_INIT1 TraceId = 1090
const SYS_ENTER_INOTIFY_INIT TraceId = 1089
const SYS_EXIT_INOTIFY_INIT TraceId = 1088
const SYS_ENTER_INOTIFY_ADD_WATCH TraceId = 1087
const SYS_EXIT_INOTIFY_ADD_WATCH TraceId = 1086
const SYS_ENTER_INOTIFY_RM_WATCH TraceId = 1085
const SYS_EXIT_INOTIFY_RM_WATCH TraceId = 1084
const SYS_ENTER_FILE_GETATTR TraceId = 1082
const SYS_EXIT_FILE_GETATTR TraceId = 1081
const SYS_ENTER_FILE_SETATTR TraceId = 1080
const SYS_EXIT_FILE_SETATTR TraceId = 1079
const SYS_ENTER_FSOPEN TraceId = 1078
const SYS_EXIT_FSOPEN TraceId = 1077
const SYS_ENTER_FSPICK TraceId = 1076
const SYS_EXIT_FSPICK TraceId = 1075
const SYS_ENTER_FSCONFIG TraceId = 1074
const SYS_EXIT_FSCONFIG TraceId = 1073
const SYS_ENTER_STATFS TraceId = 1072
const SYS_EXIT_STATFS TraceId = 1071
const SYS_ENTER_FSTATFS TraceId = 1070
const SYS_EXIT_FSTATFS TraceId = 1069
const SYS_ENTER_USTAT TraceId = 1068
const SYS_EXIT_USTAT TraceId = 1067
const SYS_ENTER_GETCWD TraceId = 1066
const SYS_EXIT_GETCWD TraceId = 1065
const SYS_ENTER_UTIMENSAT TraceId = 1064
const SYS_EXIT_UTIMENSAT TraceId = 1063
const SYS_ENTER_FUTIMESAT TraceId = 1062
const SYS_EXIT_FUTIMESAT TraceId = 1061
const SYS_ENTER_UTIMES TraceId = 1060
const SYS_EXIT_UTIMES TraceId = 1059
const SYS_ENTER_UTIME TraceId = 1058
const SYS_EXIT_UTIME TraceId = 1057
const SYS_ENTER_SYNC TraceId = 1056
const SYS_EXIT_SYNC TraceId = 1055
const SYS_ENTER_SYNCFS TraceId = 1054
const SYS_EXIT_SYNCFS TraceId = 1053
const SYS_ENTER_FSYNC TraceId = 1052
const SYS_EXIT_FSYNC TraceId = 1051
const SYS_ENTER_FDATASYNC TraceId = 1050
const SYS_EXIT_FDATASYNC TraceId = 1049
const SYS_ENTER_SYNC_FILE_RANGE TraceId = 1048
const SYS_EXIT_SYNC_FILE_RANGE TraceId = 1047
const SYS_ENTER_VMSPLICE TraceId = 1046
const SYS_EXIT_VMSPLICE TraceId = 1045
const SYS_ENTER_SPLICE TraceId = 1044
const SYS_EXIT_SPLICE TraceId = 1043
const SYS_ENTER_TEE TraceId = 1042
const SYS_EXIT_TEE TraceId = 1041
const SYS_ENTER_SETXATTRAT TraceId = 1008
const SYS_EXIT_SETXATTRAT TraceId = 1007
const SYS_ENTER_SETXATTR TraceId = 1006
const SYS_EXIT_SETXATTR TraceId = 1005
const SYS_ENTER_LSETXATTR TraceId = 1004
const SYS_EXIT_LSETXATTR TraceId = 1003
const SYS_ENTER_FSETXATTR TraceId = 1002
const SYS_EXIT_FSETXATTR TraceId = 1001
const SYS_ENTER_GETXATTRAT TraceId = 1000
const SYS_EXIT_GETXATTRAT TraceId = 999
const SYS_ENTER_GETXATTR TraceId = 998
const SYS_EXIT_GETXATTR TraceId = 997
const SYS_ENTER_LGETXATTR TraceId = 996
const SYS_EXIT_LGETXATTR TraceId = 995
const SYS_ENTER_FGETXATTR TraceId = 994
const SYS_EXIT_FGETXATTR TraceId = 993
const SYS_ENTER_LISTXATTRAT TraceId = 992
const SYS_EXIT_LISTXATTRAT TraceId = 991
const SYS_ENTER_LISTXATTR TraceId = 990
const SYS_EXIT_LISTXATTR TraceId = 989
const SYS_ENTER_LLISTXATTR TraceId = 988
const SYS_EXIT_LLISTXATTR TraceId = 987
const SYS_ENTER_FLISTXATTR TraceId = 986
const SYS_EXIT_FLISTXATTR TraceId = 985
const SYS_ENTER_REMOVEXATTRAT TraceId = 984
const SYS_EXIT_REMOVEXATTRAT TraceId = 983
const SYS_ENTER_REMOVEXATTR TraceId = 982
const SYS_EXIT_REMOVEXATTR TraceId = 981
const SYS_ENTER_LREMOVEXATTR TraceId = 980
const SYS_EXIT_LREMOVEXATTR TraceId = 979
const SYS_ENTER_FREMOVEXATTR TraceId = 978
const SYS_EXIT_FREMOVEXATTR TraceId = 977
const SYS_ENTER_UMOUNT TraceId = 976
const SYS_EXIT_UMOUNT TraceId = 975
const SYS_ENTER_OPEN_TREE TraceId = 974
const SYS_EXIT_OPEN_TREE TraceId = 973
const SYS_ENTER_MOUNT TraceId = 972
const SYS_EXIT_MOUNT TraceId = 971
const SYS_ENTER_FSMOUNT TraceId = 970
const SYS_EXIT_FSMOUNT TraceId = 969
const SYS_ENTER_MOVE_MOUNT TraceId = 968
const SYS_EXIT_MOVE_MOUNT TraceId = 967
const SYS_ENTER_PIVOT_ROOT TraceId = 966
const SYS_EXIT_PIVOT_ROOT TraceId = 965
const SYS_ENTER_MOUNT_SETATTR TraceId = 964
const SYS_EXIT_MOUNT_SETATTR TraceId = 963
const SYS_ENTER_OPEN_TREE_ATTR TraceId = 962
const SYS_EXIT_OPEN_TREE_ATTR TraceId = 961
const SYS_ENTER_STATMOUNT TraceId = 960
const SYS_EXIT_STATMOUNT TraceId = 959
const SYS_ENTER_LISTMOUNT TraceId = 958
const SYS_EXIT_LISTMOUNT TraceId = 957
const SYS_ENTER_SYSFS TraceId = 956
const SYS_EXIT_SYSFS TraceId = 955
const SYS_ENTER_CLOSE_RANGE TraceId = 954
const SYS_EXIT_CLOSE_RANGE TraceId = 953
const SYS_ENTER_DUP3 TraceId = 952
const SYS_EXIT_DUP3 TraceId = 951
const SYS_ENTER_DUP2 TraceId = 950
const SYS_EXIT_DUP2 TraceId = 949
const SYS_ENTER_DUP TraceId = 948
const SYS_EXIT_DUP TraceId = 947
const SYS_ENTER_SELECT TraceId = 942
const SYS_EXIT_SELECT TraceId = 941
const SYS_ENTER_PSELECT6 TraceId = 940
const SYS_EXIT_PSELECT6 TraceId = 939
const SYS_ENTER_POLL TraceId = 938
const SYS_EXIT_POLL TraceId = 937
const SYS_ENTER_PPOLL TraceId = 936
const SYS_EXIT_PPOLL TraceId = 935
const SYS_ENTER_GETDENTS TraceId = 934
const SYS_EXIT_GETDENTS TraceId = 933
const SYS_ENTER_GETDENTS64 TraceId = 932
const SYS_EXIT_GETDENTS64 TraceId = 931
const SYS_ENTER_IOCTL TraceId = 930
const SYS_EXIT_IOCTL TraceId = 929
const SYS_ENTER_FCNTL TraceId = 928
const SYS_EXIT_FCNTL TraceId = 927
const SYS_ENTER_MKNODAT TraceId = 926
const SYS_EXIT_MKNODAT TraceId = 925
const SYS_ENTER_MKNOD TraceId = 924
const SYS_EXIT_MKNOD TraceId = 923
const SYS_ENTER_MKDIRAT TraceId = 922
const SYS_EXIT_MKDIRAT TraceId = 921
const SYS_ENTER_MKDIR TraceId = 920
const SYS_EXIT_MKDIR TraceId = 919
const SYS_ENTER_RMDIR TraceId = 918
const SYS_EXIT_RMDIR TraceId = 917
const SYS_ENTER_UNLINKAT TraceId = 916
const SYS_EXIT_UNLINKAT TraceId = 915
const SYS_ENTER_UNLINK TraceId = 914
const SYS_EXIT_UNLINK TraceId = 913
const SYS_ENTER_SYMLINKAT TraceId = 912
const SYS_EXIT_SYMLINKAT TraceId = 911
const SYS_ENTER_SYMLINK TraceId = 910
const SYS_EXIT_SYMLINK TraceId = 909
const SYS_ENTER_LINKAT TraceId = 908
const SYS_EXIT_LINKAT TraceId = 907
const SYS_ENTER_LINK TraceId = 906
const SYS_EXIT_LINK TraceId = 905
const SYS_ENTER_RENAMEAT2 TraceId = 904
const SYS_EXIT_RENAMEAT2 TraceId = 903
const SYS_ENTER_RENAMEAT TraceId = 902
const SYS_EXIT_RENAMEAT TraceId = 901
const SYS_ENTER_RENAME TraceId = 900
const SYS_EXIT_RENAME TraceId = 899
const SYS_ENTER_PIPE2 TraceId = 898
const SYS_EXIT_PIPE2 TraceId = 897
const SYS_ENTER_PIPE TraceId = 896
const SYS_EXIT_PIPE TraceId = 895
const SYS_ENTER_EXECVE TraceId = 894
const SYS_EXIT_EXECVE TraceId = 893
const SYS_ENTER_EXECVEAT TraceId = 892
const SYS_EXIT_EXECVEAT TraceId = 891
const SYS_ENTER_NEWSTAT TraceId = 890
const SYS_EXIT_NEWSTAT TraceId = 889
const SYS_ENTER_NEWLSTAT TraceId = 888
const SYS_EXIT_NEWLSTAT TraceId = 887
const SYS_ENTER_NEWFSTATAT TraceId = 886
const SYS_EXIT_NEWFSTATAT TraceId = 885
const SYS_ENTER_NEWFSTAT TraceId = 884
const SYS_EXIT_NEWFSTAT TraceId = 883
const SYS_ENTER_READLINKAT TraceId = 882
const SYS_EXIT_READLINKAT TraceId = 881
const SYS_ENTER_READLINK TraceId = 880
const SYS_EXIT_READLINK TraceId = 879
const SYS_ENTER_STATX TraceId = 878
const SYS_EXIT_STATX TraceId = 877
const SYS_ENTER_LSEEK TraceId = 876
const SYS_EXIT_LSEEK TraceId = 875
const SYS_ENTER_READ TraceId = 874
const SYS_EXIT_READ TraceId = 873
const SYS_ENTER_WRITE TraceId = 872
const SYS_EXIT_WRITE TraceId = 871
const SYS_ENTER_PREAD64 TraceId = 870
const SYS_EXIT_PREAD64 TraceId = 869
const SYS_ENTER_PWRITE64 TraceId = 868
const SYS_EXIT_PWRITE64 TraceId = 867
const SYS_ENTER_READV TraceId = 866
const SYS_EXIT_READV TraceId = 865
const SYS_ENTER_WRITEV TraceId = 864
const SYS_EXIT_WRITEV TraceId = 863
const SYS_ENTER_PREADV TraceId = 862
const SYS_EXIT_PREADV TraceId = 861
const SYS_ENTER_PREADV2 TraceId = 860
const SYS_EXIT_PREADV2 TraceId = 859
const SYS_ENTER_PWRITEV TraceId = 858
const SYS_EXIT_PWRITEV TraceId = 857
const SYS_ENTER_PWRITEV2 TraceId = 856
const SYS_EXIT_PWRITEV2 TraceId = 855
const SYS_ENTER_SENDFILE64 TraceId = 854
const SYS_EXIT_SENDFILE64 TraceId = 853
const SYS_ENTER_COPY_FILE_RANGE TraceId = 852
const SYS_EXIT_COPY_FILE_RANGE TraceId = 851
const SYS_ENTER_TRUNCATE TraceId = 850
const SYS_EXIT_TRUNCATE TraceId = 849
const SYS_ENTER_FTRUNCATE TraceId = 848
const SYS_EXIT_FTRUNCATE TraceId = 847
const SYS_ENTER_FALLOCATE TraceId = 846
const SYS_EXIT_FALLOCATE TraceId = 845
const SYS_ENTER_FACCESSAT TraceId = 844
const SYS_EXIT_FACCESSAT TraceId = 843
const SYS_ENTER_FACCESSAT2 TraceId = 842
const SYS_EXIT_FACCESSAT2 TraceId = 841
const SYS_ENTER_ACCESS TraceId = 840
const SYS_EXIT_ACCESS TraceId = 839
const SYS_ENTER_CHDIR TraceId = 838
const SYS_EXIT_CHDIR TraceId = 837
const SYS_ENTER_FCHDIR TraceId = 836
const SYS_EXIT_FCHDIR TraceId = 835
const SYS_ENTER_CHROOT TraceId = 834
const SYS_EXIT_CHROOT TraceId = 833
const SYS_ENTER_FCHROOT TraceId = 832
const SYS_EXIT_FCHROOT TraceId = 831
const SYS_ENTER_FCHMOD TraceId = 830
const SYS_EXIT_FCHMOD TraceId = 829
const SYS_ENTER_FCHMODAT2 TraceId = 828
const SYS_EXIT_FCHMODAT2 TraceId = 827
const SYS_ENTER_FCHMODAT TraceId = 826
const SYS_EXIT_FCHMODAT TraceId = 825
const SYS_ENTER_CHMOD TraceId = 824
const SYS_EXIT_CHMOD TraceId = 823
const SYS_ENTER_FCHOWNAT TraceId = 822
const SYS_EXIT_FCHOWNAT TraceId = 821
const SYS_ENTER_CHOWN TraceId = 820
const SYS_EXIT_CHOWN TraceId = 819
const SYS_ENTER_LCHOWN TraceId = 818
const SYS_EXIT_LCHOWN TraceId = 817
const SYS_ENTER_FCHOWN TraceId = 816
const SYS_EXIT_FCHOWN TraceId = 815
const SYS_ENTER_OPEN TraceId = 814
const SYS_EXIT_OPEN TraceId = 813
const SYS_ENTER_OPENAT TraceId = 812
const SYS_EXIT_OPENAT TraceId = 811
const SYS_ENTER_OPENAT2 TraceId = 810
const SYS_EXIT_OPENAT2 TraceId = 809
const SYS_ENTER_CREAT TraceId = 808
const SYS_EXIT_CREAT TraceId = 807
const SYS_ENTER_CLOSE TraceId = 806
const SYS_EXIT_CLOSE TraceId = 805
const SYS_ENTER_VHANGUP TraceId = 804
const SYS_EXIT_VHANGUP TraceId = 803
const SYS_ENTER_MEMFD_CREATE TraceId = 802
const SYS_EXIT_MEMFD_CREATE TraceId = 801
const SYS_ENTER_USERFAULTFD TraceId = 794
const SYS_EXIT_USERFAULTFD TraceId = 793
const SYS_ENTER_MEMFD_SECRET TraceId = 792
const SYS_EXIT_MEMFD_SECRET TraceId = 791
const SYS_ENTER_MOVE_PAGES TraceId = 771
const SYS_EXIT_MOVE_PAGES TraceId = 770
const SYS_ENTER_SET_MEMPOLICY_HOME_NODE TraceId = 760
const SYS_EXIT_SET_MEMPOLICY_HOME_NODE TraceId = 759
const SYS_ENTER_MBIND TraceId = 758
const SYS_EXIT_MBIND TraceId = 757
const SYS_ENTER_SET_MEMPOLICY TraceId = 756
const SYS_EXIT_SET_MEMPOLICY TraceId = 755
const SYS_ENTER_MIGRATE_PAGES TraceId = 754
const SYS_EXIT_MIGRATE_PAGES TraceId = 753
const SYS_ENTER_GET_MEMPOLICY TraceId = 752
const SYS_EXIT_GET_MEMPOLICY TraceId = 751
const SYS_ENTER_SWAPOFF TraceId = 750
const SYS_EXIT_SWAPOFF TraceId = 749
const SYS_ENTER_SWAPON TraceId = 748
const SYS_EXIT_SWAPON TraceId = 747
const SYS_ENTER_MADVISE TraceId = 746
const SYS_EXIT_MADVISE TraceId = 745
const SYS_ENTER_PROCESS_MADVISE TraceId = 744
const SYS_EXIT_PROCESS_MADVISE TraceId = 743
const SYS_ENTER_MSEAL TraceId = 742
const SYS_EXIT_MSEAL TraceId = 741
const SYS_ENTER_PROCESS_VM_READV TraceId = 740
const SYS_EXIT_PROCESS_VM_READV TraceId = 739
const SYS_ENTER_PROCESS_VM_WRITEV TraceId = 738
const SYS_EXIT_PROCESS_VM_WRITEV TraceId = 737
const SYS_ENTER_MSYNC TraceId = 729
const SYS_EXIT_MSYNC TraceId = 728
const SYS_ENTER_MREMAP TraceId = 727
const SYS_EXIT_MREMAP TraceId = 726
const SYS_ENTER_MPROTECT TraceId = 725
const SYS_EXIT_MPROTECT TraceId = 724
const SYS_ENTER_PKEY_MPROTECT TraceId = 723
const SYS_EXIT_PKEY_MPROTECT TraceId = 722
const SYS_ENTER_PKEY_ALLOC TraceId = 721
const SYS_EXIT_PKEY_ALLOC TraceId = 720
const SYS_ENTER_PKEY_FREE TraceId = 719
const SYS_EXIT_PKEY_FREE TraceId = 718
const SYS_ENTER_BRK TraceId = 715
const SYS_EXIT_BRK TraceId = 714
const SYS_ENTER_MUNMAP TraceId = 713
const SYS_EXIT_MUNMAP TraceId = 712
const SYS_ENTER_REMAP_FILE_PAGES TraceId = 711
const SYS_EXIT_REMAP_FILE_PAGES TraceId = 710
const SYS_ENTER_MLOCK TraceId = 709
const SYS_EXIT_MLOCK TraceId = 708
const SYS_ENTER_MLOCK2 TraceId = 707
const SYS_EXIT_MLOCK2 TraceId = 706
const SYS_ENTER_MUNLOCK TraceId = 705
const SYS_EXIT_MUNLOCK TraceId = 704
const SYS_ENTER_MLOCKALL TraceId = 703
const SYS_EXIT_MLOCKALL TraceId = 702
const SYS_ENTER_MUNLOCKALL TraceId = 701
const SYS_EXIT_MUNLOCKALL TraceId = 700
const SYS_ENTER_MINCORE TraceId = 699
const SYS_EXIT_MINCORE TraceId = 698
const SYS_ENTER_READAHEAD TraceId = 631
const SYS_EXIT_READAHEAD TraceId = 630
const SYS_ENTER_FADVISE64 TraceId = 629
const SYS_EXIT_FADVISE64 TraceId = 628
const SYS_ENTER_PROCESS_MRELEASE TraceId = 619
const SYS_EXIT_PROCESS_MRELEASE TraceId = 618
const SYS_ENTER_CACHESTAT TraceId = 610
const SYS_EXIT_CACHESTAT TraceId = 609
const SYS_ENTER_RSEQ TraceId = 606
const SYS_EXIT_RSEQ TraceId = 605
const SYS_ENTER_PERF_EVENT_OPEN TraceId = 602
const SYS_EXIT_PERF_EVENT_OPEN TraceId = 601
const SYS_ENTER_BPF TraceId = 600
const SYS_EXIT_BPF TraceId = 599
const SYS_ENTER_SECCOMP TraceId = 530
const SYS_EXIT_SECCOMP TraceId = 529
const SYS_ENTER_KEXEC_FILE_LOAD TraceId = 512
const SYS_EXIT_KEXEC_FILE_LOAD TraceId = 511
const SYS_ENTER_KEXEC_LOAD TraceId = 510
const SYS_EXIT_KEXEC_LOAD TraceId = 509
const SYS_ENTER_ACCT TraceId = 508
const SYS_EXIT_ACCT TraceId = 507
const SYS_ENTER_SET_ROBUST_LIST TraceId = 503
const SYS_EXIT_SET_ROBUST_LIST TraceId = 502
const SYS_ENTER_GET_ROBUST_LIST TraceId = 501
const SYS_EXIT_GET_ROBUST_LIST TraceId = 500
const SYS_ENTER_FUTEX TraceId = 499
const SYS_EXIT_FUTEX TraceId = 498
const SYS_ENTER_FUTEX_WAITV TraceId = 497
const SYS_EXIT_FUTEX_WAITV TraceId = 496
const SYS_ENTER_FUTEX_WAKE TraceId = 495
const SYS_EXIT_FUTEX_WAKE TraceId = 494
const SYS_ENTER_FUTEX_WAIT TraceId = 493
const SYS_EXIT_FUTEX_WAIT TraceId = 492
const SYS_ENTER_FUTEX_REQUEUE TraceId = 491
const SYS_EXIT_FUTEX_REQUEUE TraceId = 490
const SYS_ENTER_GETITIMER TraceId = 475
const SYS_EXIT_GETITIMER TraceId = 474
const SYS_ENTER_ALARM TraceId = 473
const SYS_EXIT_ALARM TraceId = 472
const SYS_ENTER_SETITIMER TraceId = 471
const SYS_EXIT_SETITIMER TraceId = 470
const SYS_ENTER_TIMER_CREATE TraceId = 469
const SYS_EXIT_TIMER_CREATE TraceId = 468
const SYS_ENTER_TIMER_GETTIME TraceId = 467
const SYS_EXIT_TIMER_GETTIME TraceId = 466
const SYS_ENTER_TIMER_GETOVERRUN TraceId = 465
const SYS_EXIT_TIMER_GETOVERRUN TraceId = 464
const SYS_ENTER_TIMER_SETTIME TraceId = 463
const SYS_EXIT_TIMER_SETTIME TraceId = 462
const SYS_ENTER_TIMER_DELETE TraceId = 461
const SYS_EXIT_TIMER_DELETE TraceId = 460
const SYS_ENTER_CLOCK_SETTIME TraceId = 459
const SYS_EXIT_CLOCK_SETTIME TraceId = 458
const SYS_ENTER_CLOCK_GETTIME TraceId = 457
const SYS_EXIT_CLOCK_GETTIME TraceId = 456
const SYS_ENTER_CLOCK_ADJTIME TraceId = 455
const SYS_EXIT_CLOCK_ADJTIME TraceId = 454
const SYS_ENTER_CLOCK_GETRES TraceId = 453
const SYS_EXIT_CLOCK_GETRES TraceId = 452
const SYS_ENTER_CLOCK_NANOSLEEP TraceId = 451
const SYS_EXIT_CLOCK_NANOSLEEP TraceId = 450
const SYS_ENTER_NANOSLEEP TraceId = 445
const SYS_EXIT_NANOSLEEP TraceId = 444
const SYS_ENTER_TIME TraceId = 427
const SYS_EXIT_TIME TraceId = 426
const SYS_ENTER_GETTIMEOFDAY TraceId = 425
const SYS_EXIT_GETTIMEOFDAY TraceId = 424
const SYS_ENTER_SETTIMEOFDAY TraceId = 423
const SYS_EXIT_SETTIMEOFDAY TraceId = 422
const SYS_ENTER_ADJTIMEX TraceId = 421
const SYS_EXIT_ADJTIMEX TraceId = 420
const SYS_ENTER_KCMP TraceId = 419
const SYS_EXIT_KCMP TraceId = 418
const SYS_ENTER_DELETE_MODULE TraceId = 412
const SYS_EXIT_DELETE_MODULE TraceId = 411
const SYS_ENTER_INIT_MODULE TraceId = 410
const SYS_EXIT_INIT_MODULE TraceId = 409
const SYS_ENTER_FINIT_MODULE TraceId = 408
const SYS_EXIT_FINIT_MODULE TraceId = 407
const SYS_ENTER_SYSLOG TraceId = 352
const SYS_EXIT_SYSLOG TraceId = 351
const SYS_ENTER_MEMBARRIER TraceId = 347
const SYS_EXIT_MEMBARRIER TraceId = 346
const SYS_ENTER_SCHED_SETSCHEDULER TraceId = 341
const SYS_EXIT_SCHED_SETSCHEDULER TraceId = 340
const SYS_ENTER_SCHED_SETPARAM TraceId = 339
const SYS_EXIT_SCHED_SETPARAM TraceId = 338
const SYS_ENTER_SCHED_SETATTR TraceId = 337
const SYS_EXIT_SCHED_SETATTR TraceId = 336
const SYS_ENTER_SCHED_GETSCHEDULER TraceId = 335
const SYS_EXIT_SCHED_GETSCHEDULER TraceId = 334
const SYS_ENTER_SCHED_GETPARAM TraceId = 333
const SYS_EXIT_SCHED_GETPARAM TraceId = 332
const SYS_ENTER_SCHED_GETATTR TraceId = 331
const SYS_EXIT_SCHED_GETATTR TraceId = 330
const SYS_ENTER_SCHED_SETAFFINITY TraceId = 329
const SYS_EXIT_SCHED_SETAFFINITY TraceId = 328
const SYS_ENTER_SCHED_GETAFFINITY TraceId = 327
const SYS_EXIT_SCHED_GETAFFINITY TraceId = 326
const SYS_ENTER_SCHED_YIELD TraceId = 325
const SYS_EXIT_SCHED_YIELD TraceId = 324
const SYS_ENTER_SCHED_GET_PRIORITY_MAX TraceId = 323
const SYS_EXIT_SCHED_GET_PRIORITY_MAX TraceId = 322
const SYS_ENTER_SCHED_GET_PRIORITY_MIN TraceId = 321
const SYS_EXIT_SCHED_GET_PRIORITY_MIN TraceId = 320
const SYS_ENTER_SCHED_RR_GET_INTERVAL TraceId = 319
const SYS_EXIT_SCHED_RR_GET_INTERVAL TraceId = 318
const SYS_ENTER_GETGROUPS TraceId = 286
const SYS_EXIT_GETGROUPS TraceId = 285
const SYS_ENTER_SETGROUPS TraceId = 284
const SYS_EXIT_SETGROUPS TraceId = 283
const SYS_ENTER_REBOOT TraceId = 282
const SYS_EXIT_REBOOT TraceId = 281
const SYS_ENTER_LISTNS TraceId = 277
const SYS_EXIT_LISTNS TraceId = 276
const SYS_ENTER_SETNS TraceId = 275
const SYS_EXIT_SETNS TraceId = 274
const SYS_ENTER_PIDFD_OPEN TraceId = 273
const SYS_EXIT_PIDFD_OPEN TraceId = 272
const SYS_ENTER_PIDFD_GETFD TraceId = 271
const SYS_EXIT_PIDFD_GETFD TraceId = 270
const SYS_ENTER_SETPRIORITY TraceId = 265
const SYS_EXIT_SETPRIORITY TraceId = 264
const SYS_ENTER_GETPRIORITY TraceId = 263
const SYS_EXIT_GETPRIORITY TraceId = 262
const SYS_ENTER_SETREGID TraceId = 261
const SYS_EXIT_SETREGID TraceId = 260
const SYS_ENTER_SETGID TraceId = 259
const SYS_EXIT_SETGID TraceId = 258
const SYS_ENTER_SETREUID TraceId = 257
const SYS_EXIT_SETREUID TraceId = 256
const SYS_ENTER_SETUID TraceId = 255
const SYS_EXIT_SETUID TraceId = 254
const SYS_ENTER_SETRESUID TraceId = 253
const SYS_EXIT_SETRESUID TraceId = 252
const SYS_ENTER_GETRESUID TraceId = 251
const SYS_EXIT_GETRESUID TraceId = 250
const SYS_ENTER_SETRESGID TraceId = 249
const SYS_EXIT_SETRESGID TraceId = 248
const SYS_ENTER_GETRESGID TraceId = 247
const SYS_EXIT_GETRESGID TraceId = 246
const SYS_ENTER_SETFSUID TraceId = 245
const SYS_EXIT_SETFSUID TraceId = 244
const SYS_ENTER_SETFSGID TraceId = 243
const SYS_EXIT_SETFSGID TraceId = 242
const SYS_ENTER_GETPID TraceId = 241
const SYS_EXIT_GETPID TraceId = 240
const SYS_ENTER_GETTID TraceId = 239
const SYS_EXIT_GETTID TraceId = 238
const SYS_ENTER_GETPPID TraceId = 237
const SYS_EXIT_GETPPID TraceId = 236
const SYS_ENTER_GETUID TraceId = 235
const SYS_EXIT_GETUID TraceId = 234
const SYS_ENTER_GETEUID TraceId = 233
const SYS_EXIT_GETEUID TraceId = 232
const SYS_ENTER_GETGID TraceId = 231
const SYS_EXIT_GETGID TraceId = 230
const SYS_ENTER_GETEGID TraceId = 229
const SYS_EXIT_GETEGID TraceId = 228
const SYS_ENTER_TIMES TraceId = 227
const SYS_EXIT_TIMES TraceId = 226
const SYS_ENTER_SETPGID TraceId = 225
const SYS_EXIT_SETPGID TraceId = 224
const SYS_ENTER_GETPGID TraceId = 223
const SYS_EXIT_GETPGID TraceId = 222
const SYS_ENTER_GETPGRP TraceId = 221
const SYS_EXIT_GETPGRP TraceId = 220
const SYS_ENTER_GETSID TraceId = 219
const SYS_EXIT_GETSID TraceId = 218
const SYS_ENTER_SETSID TraceId = 217
const SYS_EXIT_SETSID TraceId = 216
const SYS_ENTER_NEWUNAME TraceId = 215
const SYS_EXIT_NEWUNAME TraceId = 214
const SYS_ENTER_SETHOSTNAME TraceId = 213
const SYS_EXIT_SETHOSTNAME TraceId = 212
const SYS_ENTER_SETDOMAINNAME TraceId = 211
const SYS_EXIT_SETDOMAINNAME TraceId = 210
const SYS_ENTER_GETRLIMIT TraceId = 209
const SYS_EXIT_GETRLIMIT TraceId = 208
const SYS_ENTER_PRLIMIT64 TraceId = 207
const SYS_EXIT_PRLIMIT64 TraceId = 206
const SYS_ENTER_SETRLIMIT TraceId = 205
const SYS_EXIT_SETRLIMIT TraceId = 204
const SYS_ENTER_GETRUSAGE TraceId = 203
const SYS_EXIT_GETRUSAGE TraceId = 202
const SYS_ENTER_UMASK TraceId = 201
const SYS_EXIT_UMASK TraceId = 200
const SYS_ENTER_PRCTL TraceId = 199
const SYS_EXIT_PRCTL TraceId = 198
const SYS_ENTER_GETCPU TraceId = 197
const SYS_EXIT_GETCPU TraceId = 196
const SYS_ENTER_SYSINFO TraceId = 195
const SYS_EXIT_SYSINFO TraceId = 194
const SYS_ENTER_RESTART_SYSCALL TraceId = 191
const SYS_EXIT_RESTART_SYSCALL TraceId = 190
const SYS_ENTER_RT_SIGPROCMASK TraceId = 189
const SYS_EXIT_RT_SIGPROCMASK TraceId = 188
const SYS_ENTER_RT_SIGPENDING TraceId = 187
const SYS_EXIT_RT_SIGPENDING TraceId = 186
const SYS_ENTER_RT_SIGTIMEDWAIT TraceId = 185
const SYS_EXIT_RT_SIGTIMEDWAIT TraceId = 184
const SYS_ENTER_KILL TraceId = 183
const SYS_EXIT_KILL TraceId = 182
const SYS_ENTER_PIDFD_SEND_SIGNAL TraceId = 181
const SYS_EXIT_PIDFD_SEND_SIGNAL TraceId = 180
const SYS_ENTER_TGKILL TraceId = 179
const SYS_EXIT_TGKILL TraceId = 178
const SYS_ENTER_TKILL TraceId = 177
const SYS_EXIT_TKILL TraceId = 176
const SYS_ENTER_RT_SIGQUEUEINFO TraceId = 175
const SYS_EXIT_RT_SIGQUEUEINFO TraceId = 174
const SYS_ENTER_RT_TGSIGQUEUEINFO TraceId = 173
const SYS_EXIT_RT_TGSIGQUEUEINFO TraceId = 172
const SYS_ENTER_SIGALTSTACK TraceId = 171
const SYS_EXIT_SIGALTSTACK TraceId = 170
const SYS_ENTER_RT_SIGACTION TraceId = 169
const SYS_EXIT_RT_SIGACTION TraceId = 168
const SYS_ENTER_PAUSE TraceId = 167
const SYS_EXIT_PAUSE TraceId = 166
const SYS_ENTER_RT_SIGSUSPEND TraceId = 165
const SYS_EXIT_RT_SIGSUSPEND TraceId = 164
const SYS_ENTER_PTRACE TraceId = 163
const SYS_EXIT_PTRACE TraceId = 162
const SYS_ENTER_CAPGET TraceId = 161
const SYS_EXIT_CAPGET TraceId = 160
const SYS_ENTER_CAPSET TraceId = 159
const SYS_EXIT_CAPSET TraceId = 158
const SYS_ENTER_EXIT TraceId = 150
const SYS_ENTER_EXIT_GROUP TraceId = 148
const SYS_ENTER_WAITID TraceId = 146
const SYS_EXIT_WAITID TraceId = 145
const SYS_ENTER_WAIT4 TraceId = 144
const SYS_EXIT_WAIT4 TraceId = 143
const SYS_ENTER_PERSONALITY TraceId = 139
const SYS_EXIT_PERSONALITY TraceId = 138
const SYS_ENTER_SET_TID_ADDRESS TraceId = 134
const SYS_EXIT_SET_TID_ADDRESS TraceId = 133
const SYS_ENTER_FORK TraceId = 132
const SYS_EXIT_FORK TraceId = 131
const SYS_ENTER_VFORK TraceId = 130
const SYS_EXIT_VFORK TraceId = 129
const SYS_ENTER_CLONE TraceId = 128
const SYS_EXIT_CLONE TraceId = 127
const SYS_ENTER_CLONE3 TraceId = 126
const SYS_EXIT_CLONE3 TraceId = 125
const SYS_ENTER_UNSHARE TraceId = 124
const SYS_EXIT_UNSHARE TraceId = 123
const SYS_ENTER_MAP_SHADOW_STACK TraceId = 119
const SYS_EXIT_MAP_SHADOW_STACK TraceId = 118
const SYS_ENTER_URETPROBE TraceId = 117
const SYS_EXIT_URETPROBE TraceId = 116
const SYS_ENTER_UPROBE TraceId = 115
const SYS_EXIT_UPROBE TraceId = 114
const SYS_ENTER_ARCH_PRCTL TraceId = 102
const SYS_EXIT_ARCH_PRCTL TraceId = 101
const SYS_ENTER_MMAP TraceId = 100
const SYS_EXIT_MMAP TraceId = 99
const SYS_ENTER_MODIFY_LDT TraceId = 98
const SYS_EXIT_MODIFY_LDT TraceId = 97
const SYS_ENTER_IOPERM TraceId = 95
const SYS_EXIT_IOPERM TraceId = 94
const SYS_ENTER_IOPL TraceId = 93
const SYS_EXIT_IOPL TraceId = 92
const SYS_ENTER_RT_SIGRETURN TraceId = 57

type OpenEvent struct {
	EventType      EventType
	TraceId        TraceId
	Time           uint64
	Pid            uint32
	Tid            uint32
	Flags          int32
	Filename       [MAX_FILENAME_LENGTH]byte
	Comm           [MAX_PROGNAME_LENGTH]byte
	Dirfd          int32
	SchemaVersion  uint32
	FilenameStatus uint32
	SchemaReserved uint32
}

func (o OpenEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Flags:%v Filename:%v Comm:%v Dirfd:%v SchemaVersion:%v FilenameStatus:%v SchemaReserved:%v", o.EventType, o.TraceId, o.Time, o.Pid, o.Tid, o.Flags, StringValue(o.Filename[:]), StringValue(o.Comm[:]), o.Dirfd, o.SchemaVersion, o.FilenameStatus, o.SchemaReserved)
}

func (o OpenEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*OpenEvent)
	if !ok {
		return false
	}
	return o.EventType == otherConcrete.EventType && o.TraceId == otherConcrete.TraceId && o.Time == otherConcrete.Time && o.Pid == otherConcrete.Pid && o.Tid == otherConcrete.Tid && o.Flags == otherConcrete.Flags && o.Filename == otherConcrete.Filename && o.Comm == otherConcrete.Comm && o.Dirfd == otherConcrete.Dirfd && o.SchemaVersion == otherConcrete.SchemaVersion && o.FilenameStatus == otherConcrete.FilenameStatus && o.SchemaReserved == otherConcrete.SchemaReserved
}

func (o *OpenEvent) GetEventType() EventType {
	return o.EventType
}

func (o *OpenEvent) GetTraceId() TraceId {
	return o.TraceId
}

func (o *OpenEvent) GetPid() uint32 {
	return o.Pid
}

func (o *OpenEvent) GetTid() uint32 {
	return o.Tid
}

func (o *OpenEvent) GetTime() uint64 {
	return o.Time
}

var poolOfOpenEvents = sync.Pool{
	New: func() any { return &OpenEvent{} },
}

func NewOpenEvent(raw []byte) *OpenEvent {
	if len(raw) < 316 {
		return nil
	}
	o := poolOfOpenEvents.Get().(*OpenEvent)
	o.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	o.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	o.Time = binary.LittleEndian.Uint64(raw[8:])
	o.Pid = binary.LittleEndian.Uint32(raw[16:])
	o.Tid = binary.LittleEndian.Uint32(raw[20:])
	o.Flags = int32(binary.LittleEndian.Uint32(raw[24:]))
	copy(o.Filename[:], raw[28:284])
	copy(o.Comm[:], raw[284:300])
	o.Dirfd = int32(binary.LittleEndian.Uint32(raw[300:]))
	o.SchemaVersion = binary.LittleEndian.Uint32(raw[304:])
	o.FilenameStatus = binary.LittleEndian.Uint32(raw[308:])
	o.SchemaReserved = binary.LittleEndian.Uint32(raw[312:])
	return o
}

func (o *OpenEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, o)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (o *OpenEvent) Recycle() {
	poolOfOpenEvents.Put(o)
}

type OpenNameFixupEvent struct {
	EventType EventType
	TraceId   TraceId
	Tid       uint32
	Filename  [MAX_FILENAME_LENGTH]byte
	Slot      uint32
}

func (o OpenNameFixupEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Tid:%v Filename:%v Slot:%v", o.EventType, o.TraceId, o.Tid, StringValue(o.Filename[:]), o.Slot)
}

func (o OpenNameFixupEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*OpenNameFixupEvent)
	if !ok {
		return false
	}
	return o.EventType == otherConcrete.EventType && o.TraceId == otherConcrete.TraceId && o.Tid == otherConcrete.Tid && o.Filename == otherConcrete.Filename && o.Slot == otherConcrete.Slot
}

func (o *OpenNameFixupEvent) GetEventType() EventType {
	return o.EventType
}

func (o *OpenNameFixupEvent) GetTraceId() TraceId {
	return o.TraceId
}

func (o *OpenNameFixupEvent) GetTid() uint32 {
	return o.Tid
}

var poolOfOpenNameFixupEvents = sync.Pool{
	New: func() any { return &OpenNameFixupEvent{} },
}

func NewOpenNameFixupEvent(raw []byte) *OpenNameFixupEvent {
	if len(raw) < 272 {
		return nil
	}
	o := poolOfOpenNameFixupEvents.Get().(*OpenNameFixupEvent)
	o.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	o.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	o.Tid = binary.LittleEndian.Uint32(raw[8:])
	copy(o.Filename[:], raw[12:268])
	o.Slot = binary.LittleEndian.Uint32(raw[268:])
	return o
}

func (o *OpenNameFixupEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, o)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (o *OpenNameFixupEvent) Recycle() {
	poolOfOpenNameFixupEvents.Put(o)
}

type LongNameFixupEvent struct {
	EventType EventType
	TraceId   TraceId
	Tid       uint32
	Slot      uint32
	Filename  [MAX_PATH_LENGTH]byte
}

func (l LongNameFixupEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Tid:%v Slot:%v Filename:%v", l.EventType, l.TraceId, l.Tid, l.Slot, StringValue(l.Filename[:]))
}

func (l LongNameFixupEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*LongNameFixupEvent)
	if !ok {
		return false
	}
	return l.EventType == otherConcrete.EventType && l.TraceId == otherConcrete.TraceId && l.Tid == otherConcrete.Tid && l.Slot == otherConcrete.Slot && l.Filename == otherConcrete.Filename
}

func (l *LongNameFixupEvent) GetEventType() EventType {
	return l.EventType
}

func (l *LongNameFixupEvent) GetTraceId() TraceId {
	return l.TraceId
}

func (l *LongNameFixupEvent) GetTid() uint32 {
	return l.Tid
}

var poolOfLongNameFixupEvents = sync.Pool{
	New: func() any { return &LongNameFixupEvent{} },
}

func NewLongNameFixupEvent(raw []byte) *LongNameFixupEvent {
	if len(raw) < 4112 {
		return nil
	}
	l := poolOfLongNameFixupEvents.Get().(*LongNameFixupEvent)
	l.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	l.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	l.Tid = binary.LittleEndian.Uint32(raw[8:])
	l.Slot = binary.LittleEndian.Uint32(raw[12:])
	copy(l.Filename[:], raw[16:4112])
	return l
}

func (l *LongNameFixupEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, l)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (l *LongNameFixupEvent) Recycle() {
	poolOfLongNameFixupEvents.Put(l)
}

type ExecEvent struct {
	EventType      EventType
	TraceId        TraceId
	Time           uint64
	Pid            uint32
	Tid            uint32
	Dirfd          int32
	Flags          int32
	Filename       [MAX_FILENAME_LENGTH]byte
	Comm           [MAX_PROGNAME_LENGTH]byte
	FilenameStatus uint32
	SchemaVersion  uint32
}

func (e ExecEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Dirfd:%v Flags:%v Filename:%v Comm:%v FilenameStatus:%v SchemaVersion:%v", e.EventType, e.TraceId, e.Time, e.Pid, e.Tid, e.Dirfd, e.Flags, StringValue(e.Filename[:]), StringValue(e.Comm[:]), e.FilenameStatus, e.SchemaVersion)
}

func (e ExecEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*ExecEvent)
	if !ok {
		return false
	}
	return e.EventType == otherConcrete.EventType && e.TraceId == otherConcrete.TraceId && e.Time == otherConcrete.Time && e.Pid == otherConcrete.Pid && e.Tid == otherConcrete.Tid && e.Dirfd == otherConcrete.Dirfd && e.Flags == otherConcrete.Flags && e.Filename == otherConcrete.Filename && e.Comm == otherConcrete.Comm && e.FilenameStatus == otherConcrete.FilenameStatus && e.SchemaVersion == otherConcrete.SchemaVersion
}

func (e *ExecEvent) GetEventType() EventType {
	return e.EventType
}

func (e *ExecEvent) GetTraceId() TraceId {
	return e.TraceId
}

func (e *ExecEvent) GetPid() uint32 {
	return e.Pid
}

func (e *ExecEvent) GetTid() uint32 {
	return e.Tid
}

func (e *ExecEvent) GetTime() uint64 {
	return e.Time
}

var poolOfExecEvents = sync.Pool{
	New: func() any { return &ExecEvent{} },
}

func NewExecEvent(raw []byte) *ExecEvent {
	if len(raw) < 312 {
		return nil
	}
	e := poolOfExecEvents.Get().(*ExecEvent)
	e.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	e.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	e.Time = binary.LittleEndian.Uint64(raw[8:])
	e.Pid = binary.LittleEndian.Uint32(raw[16:])
	e.Tid = binary.LittleEndian.Uint32(raw[20:])
	e.Dirfd = int32(binary.LittleEndian.Uint32(raw[24:]))
	e.Flags = int32(binary.LittleEndian.Uint32(raw[28:]))
	copy(e.Filename[:], raw[32:288])
	copy(e.Comm[:], raw[288:304])
	e.FilenameStatus = binary.LittleEndian.Uint32(raw[304:])
	e.SchemaVersion = binary.LittleEndian.Uint32(raw[308:])
	return e
}

func (e *ExecEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, e)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (e *ExecEvent) Recycle() {
	poolOfExecEvents.Put(e)
}

type NullEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
}

func (n NullEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v", n.EventType, n.TraceId, n.Time, n.Pid, n.Tid)
}

func (n NullEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*NullEvent)
	if !ok {
		return false
	}
	return n.EventType == otherConcrete.EventType && n.TraceId == otherConcrete.TraceId && n.Time == otherConcrete.Time && n.Pid == otherConcrete.Pid && n.Tid == otherConcrete.Tid
}

func (n *NullEvent) GetEventType() EventType {
	return n.EventType
}

func (n *NullEvent) GetTraceId() TraceId {
	return n.TraceId
}

func (n *NullEvent) GetPid() uint32 {
	return n.Pid
}

func (n *NullEvent) GetTid() uint32 {
	return n.Tid
}

func (n *NullEvent) GetTime() uint64 {
	return n.Time
}

var poolOfNullEvents = sync.Pool{
	New: func() any { return &NullEvent{} },
}

func NewNullEvent(raw []byte) *NullEvent {
	if len(raw) < 24 {
		return nil
	}
	n := poolOfNullEvents.Get().(*NullEvent)
	n.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	n.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	n.Time = binary.LittleEndian.Uint64(raw[8:])
	n.Pid = binary.LittleEndian.Uint32(raw[16:])
	n.Tid = binary.LittleEndian.Uint32(raw[20:])
	return n
}

func (n *NullEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, n)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (n *NullEvent) Recycle() {
	poolOfNullEvents.Put(n)
}

type FdEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	Fd            int32
	FileIdent     uint32
	Flags         uint32
	Size          uint64
	SizeValid     uint32
	SchemaVersion uint32
	NameLen       uint32
	Name          [IOR_FD_NAME_LENGTH]byte
}

func (f FdEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v FileIdent:%v Flags:%v Size:%v SizeValid:%v SchemaVersion:%v NameLen:%v Name:%v", f.EventType, f.TraceId, f.Time, f.Pid, f.Tid, f.Fd, f.FileIdent, f.Flags, f.Size, f.SizeValid, f.SchemaVersion, f.NameLen, StringValue(f.Name[:]))
}

func (f FdEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*FdEvent)
	if !ok {
		return false
	}
	return f.EventType == otherConcrete.EventType && f.TraceId == otherConcrete.TraceId && f.Time == otherConcrete.Time && f.Pid == otherConcrete.Pid && f.Tid == otherConcrete.Tid && f.Fd == otherConcrete.Fd && f.FileIdent == otherConcrete.FileIdent && f.Flags == otherConcrete.Flags && f.Size == otherConcrete.Size && f.SizeValid == otherConcrete.SizeValid && f.SchemaVersion == otherConcrete.SchemaVersion && f.NameLen == otherConcrete.NameLen && f.Name == otherConcrete.Name
}

func (f *FdEvent) GetEventType() EventType {
	return f.EventType
}

func (f *FdEvent) GetTraceId() TraceId {
	return f.TraceId
}

func (f *FdEvent) GetPid() uint32 {
	return f.Pid
}

func (f *FdEvent) GetTid() uint32 {
	return f.Tid
}

func (f *FdEvent) GetTime() uint64 {
	return f.Time
}

var poolOfFdEvents = sync.Pool{
	New: func() any { return &FdEvent{} },
}

func NewFdEvent(raw []byte) *FdEvent { return NewFdEventFast(raw) }

func (f *FdEvent) Bytes() ([]byte, error) {
	size := 32
	if f.EventType == ENTER_FD_SIZE_EVENT || f.SchemaVersion != 0 {
		size = 48
	}
	raw := make([]byte, size)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(f.EventType))
	binary.LittleEndian.PutUint32(raw[4:8], uint32(f.TraceId))
	binary.LittleEndian.PutUint64(raw[8:16], f.Time)
	binary.LittleEndian.PutUint32(raw[16:20], f.Pid)
	binary.LittleEndian.PutUint32(raw[20:24], f.Tid)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(f.Fd))
	binary.LittleEndian.PutUint32(raw[28:32], f.FileIdent)
	if size == 48 {
		binary.LittleEndian.PutUint32(raw[28:32], f.Flags)
		binary.LittleEndian.PutUint64(raw[32:40], f.Size)
		binary.LittleEndian.PutUint32(raw[40:44], f.SizeValid)
		binary.LittleEndian.PutUint32(raw[44:48], f.SchemaVersion)
	}
	if f.EventType == ENTER_FD_NAME_EVENT {
		raw = append(raw[:32], make([]byte, 4+IOR_FD_NAME_LENGTH)...)
		binary.LittleEndian.PutUint32(raw[28:32], f.FileIdent)
		binary.LittleEndian.PutUint32(raw[32:36], f.NameLen)
		copy(raw[36:], f.Name[:])
	}
	return raw, nil
}

func (f *FdEvent) Recycle() {
	poolOfFdEvents.Put(f)
}

type FdSizeEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	Fd            int32
	Flags         uint32
	Size          uint64
	SizeValid     uint32
	SchemaVersion uint32
}

func (f FdSizeEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v Flags:%v Size:%v SizeValid:%v SchemaVersion:%v", f.EventType, f.TraceId, f.Time, f.Pid, f.Tid, f.Fd, f.Flags, f.Size, f.SizeValid, f.SchemaVersion)
}

func (f FdSizeEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*FdSizeEvent)
	if !ok {
		return false
	}
	return f.EventType == otherConcrete.EventType && f.TraceId == otherConcrete.TraceId && f.Time == otherConcrete.Time && f.Pid == otherConcrete.Pid && f.Tid == otherConcrete.Tid && f.Fd == otherConcrete.Fd && f.Flags == otherConcrete.Flags && f.Size == otherConcrete.Size && f.SizeValid == otherConcrete.SizeValid && f.SchemaVersion == otherConcrete.SchemaVersion
}

func (f *FdSizeEvent) GetEventType() EventType {
	return f.EventType
}

func (f *FdSizeEvent) GetTraceId() TraceId {
	return f.TraceId
}

func (f *FdSizeEvent) GetPid() uint32 {
	return f.Pid
}

func (f *FdSizeEvent) GetTid() uint32 {
	return f.Tid
}

func (f *FdSizeEvent) GetTime() uint64 {
	return f.Time
}

var poolOfFdSizeEvents = sync.Pool{
	New: func() any { return &FdSizeEvent{} },
}

func NewFdSizeEvent(raw []byte) *FdSizeEvent { return NewFdSizeEventFast(raw) }

func (f *FdSizeEvent) Bytes() ([]byte, error) {
	raw := make([]byte, 48)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(f.EventType))
	binary.LittleEndian.PutUint32(raw[4:8], uint32(f.TraceId))
	binary.LittleEndian.PutUint64(raw[8:16], f.Time)
	binary.LittleEndian.PutUint32(raw[16:20], f.Pid)
	binary.LittleEndian.PutUint32(raw[20:24], f.Tid)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(f.Fd))
	binary.LittleEndian.PutUint32(raw[28:32], f.Flags)
	binary.LittleEndian.PutUint64(raw[32:40], f.Size)
	binary.LittleEndian.PutUint32(raw[40:44], f.SizeValid)
	binary.LittleEndian.PutUint32(raw[44:48], f.SchemaVersion)
	return raw, nil
}

func (f *FdSizeEvent) Recycle() {
	poolOfFdSizeEvents.Put(f)
}

type RetEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Ret       int64
	Pid       uint32
	Tid       uint32
	RetType   uint32
	FileIdent uint32
}

func (r RetEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Ret:%v Pid:%v Tid:%v RetType:%v FileIdent:%v", r.EventType, r.TraceId, r.Time, r.Ret, r.Pid, r.Tid, r.RetType, r.FileIdent)
}

func (r RetEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*RetEvent)
	if !ok {
		return false
	}
	return r.EventType == otherConcrete.EventType && r.TraceId == otherConcrete.TraceId && r.Time == otherConcrete.Time && r.Ret == otherConcrete.Ret && r.Pid == otherConcrete.Pid && r.Tid == otherConcrete.Tid && r.RetType == otherConcrete.RetType && r.FileIdent == otherConcrete.FileIdent
}

func (r *RetEvent) GetEventType() EventType {
	return r.EventType
}

func (r *RetEvent) GetTraceId() TraceId {
	return r.TraceId
}

func (r *RetEvent) GetPid() uint32 {
	return r.Pid
}

func (r *RetEvent) GetTid() uint32 {
	return r.Tid
}

func (r *RetEvent) GetTime() uint64 {
	return r.Time
}

// GetRet returns the syscall return value carried by this event.
func (r *RetEvent) GetRet() int64 {
	return r.Ret
}

var poolOfRetEvents = sync.Pool{
	New: func() any { return &RetEvent{} },
}

func NewRetEvent(raw []byte) *RetEvent {
	if len(raw) < 40 {
		return nil
	}
	r := poolOfRetEvents.Get().(*RetEvent)
	r.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	r.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	r.Time = binary.LittleEndian.Uint64(raw[8:])
	r.Ret = int64(binary.LittleEndian.Uint64(raw[16:]))
	r.Pid = binary.LittleEndian.Uint32(raw[24:])
	r.Tid = binary.LittleEndian.Uint32(raw[28:])
	r.RetType = binary.LittleEndian.Uint32(raw[32:])
	r.FileIdent = binary.LittleEndian.Uint32(raw[36:])
	return r
}

func (r *RetEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, r)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (r *RetEvent) Recycle() {
	poolOfRetEvents.Put(r)
}

type NameEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	Oldname       [MAX_FILENAME_LENGTH]byte
	Newname       [MAX_FILENAME_LENGTH]byte
	Olddirfd      int32
	Newdirfd      int32
	OldnameStatus uint32
	NewnameStatus uint32
	Flags         uint32
	SchemaVersion uint32
}

func (n NameEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Oldname:%v Newname:%v Olddirfd:%v Newdirfd:%v OldnameStatus:%v NewnameStatus:%v Flags:%v SchemaVersion:%v", n.EventType, n.TraceId, n.Time, n.Pid, n.Tid, StringValue(n.Oldname[:]), StringValue(n.Newname[:]), n.Olddirfd, n.Newdirfd, n.OldnameStatus, n.NewnameStatus, n.Flags, n.SchemaVersion)
}

func (n NameEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*NameEvent)
	if !ok {
		return false
	}
	return n.EventType == otherConcrete.EventType && n.TraceId == otherConcrete.TraceId && n.Time == otherConcrete.Time && n.Pid == otherConcrete.Pid && n.Tid == otherConcrete.Tid && n.Oldname == otherConcrete.Oldname && n.Newname == otherConcrete.Newname && n.Olddirfd == otherConcrete.Olddirfd && n.Newdirfd == otherConcrete.Newdirfd && n.OldnameStatus == otherConcrete.OldnameStatus && n.NewnameStatus == otherConcrete.NewnameStatus && n.Flags == otherConcrete.Flags && n.SchemaVersion == otherConcrete.SchemaVersion
}

func (n *NameEvent) GetEventType() EventType {
	return n.EventType
}

func (n *NameEvent) GetTraceId() TraceId {
	return n.TraceId
}

func (n *NameEvent) GetPid() uint32 {
	return n.Pid
}

func (n *NameEvent) GetTid() uint32 {
	return n.Tid
}

func (n *NameEvent) GetTime() uint64 {
	return n.Time
}

var poolOfNameEvents = sync.Pool{
	New: func() any { return &NameEvent{} },
}

func NewNameEvent(raw []byte) *NameEvent {
	if len(raw) < 560 {
		return nil
	}
	n := poolOfNameEvents.Get().(*NameEvent)
	n.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	n.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	n.Time = binary.LittleEndian.Uint64(raw[8:])
	n.Pid = binary.LittleEndian.Uint32(raw[16:])
	n.Tid = binary.LittleEndian.Uint32(raw[20:])
	copy(n.Oldname[:], raw[24:280])
	copy(n.Newname[:], raw[280:536])
	n.Olddirfd = int32(binary.LittleEndian.Uint32(raw[536:]))
	n.Newdirfd = int32(binary.LittleEndian.Uint32(raw[540:]))
	n.OldnameStatus = binary.LittleEndian.Uint32(raw[544:])
	n.NewnameStatus = binary.LittleEndian.Uint32(raw[548:])
	n.Flags = binary.LittleEndian.Uint32(raw[552:])
	n.SchemaVersion = binary.LittleEndian.Uint32(raw[556:])
	return n
}

func (n *NameEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, n)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (n *NameEvent) Recycle() {
	poolOfNameEvents.Put(n)
}

type PathEvent struct {
	EventType      EventType
	TraceId        TraceId
	Time           uint64
	Pid            uint32
	Tid            uint32
	Pathname       [MAX_FILENAME_LENGTH]byte
	Dirfd          int32
	PathnameStatus uint32
	Flags          uint32
	SchemaVersion  uint32
	TargetStatus   uint32
	SizeValid      uint32
	Size           uint64
}

func (p PathEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Pathname:%v Dirfd:%v PathnameStatus:%v Flags:%v SchemaVersion:%v TargetStatus:%v SizeValid:%v Size:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, StringValue(p.Pathname[:]), p.Dirfd, p.PathnameStatus, p.Flags, p.SchemaVersion, p.TargetStatus, p.SizeValid, p.Size)
}

func (p PathEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*PathEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.Pathname == otherConcrete.Pathname && p.Dirfd == otherConcrete.Dirfd && p.PathnameStatus == otherConcrete.PathnameStatus && p.Flags == otherConcrete.Flags && p.SchemaVersion == otherConcrete.SchemaVersion && p.TargetStatus == otherConcrete.TargetStatus && p.SizeValid == otherConcrete.SizeValid && p.Size == otherConcrete.Size
}

func (p *PathEvent) GetEventType() EventType {
	return p.EventType
}

func (p *PathEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *PathEvent) GetPid() uint32 {
	return p.Pid
}

func (p *PathEvent) GetTid() uint32 {
	return p.Tid
}

func (p *PathEvent) GetTime() uint64 {
	return p.Time
}

var poolOfPathEvents = sync.Pool{
	New: func() any { return &PathEvent{} },
}

func NewPathEvent(raw []byte) *PathEvent {
	if len(raw) < 312 {
		return nil
	}
	p := poolOfPathEvents.Get().(*PathEvent)
	p.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	p.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	p.Time = binary.LittleEndian.Uint64(raw[8:])
	p.Pid = binary.LittleEndian.Uint32(raw[16:])
	p.Tid = binary.LittleEndian.Uint32(raw[20:])
	copy(p.Pathname[:], raw[24:280])
	p.Dirfd = int32(binary.LittleEndian.Uint32(raw[280:]))
	p.PathnameStatus = binary.LittleEndian.Uint32(raw[284:])
	p.Flags = binary.LittleEndian.Uint32(raw[288:])
	p.SchemaVersion = binary.LittleEndian.Uint32(raw[292:])
	p.TargetStatus = binary.LittleEndian.Uint32(raw[296:])
	p.SizeValid = binary.LittleEndian.Uint32(raw[300:])
	p.Size = binary.LittleEndian.Uint64(raw[304:])
	return p
}

func (p *PathEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *PathEvent) Recycle() {
	poolOfPathEvents.Put(p)
}

type FdPathEvent struct {
	EventType      EventType
	TraceId        TraceId
	Time           uint64
	Pid            uint32
	Tid            uint32
	Fd             int32
	Dirfd          int32
	Pathname       [MAX_FILENAME_LENGTH]byte
	PathnameStatus uint32
	Flags          uint32
	SchemaVersion  uint32
}

func (f FdPathEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v Dirfd:%v Pathname:%v PathnameStatus:%v Flags:%v SchemaVersion:%v", f.EventType, f.TraceId, f.Time, f.Pid, f.Tid, f.Fd, f.Dirfd, StringValue(f.Pathname[:]), f.PathnameStatus, f.Flags, f.SchemaVersion)
}

func (f FdPathEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*FdPathEvent)
	if !ok {
		return false
	}
	return f.EventType == otherConcrete.EventType && f.TraceId == otherConcrete.TraceId && f.Time == otherConcrete.Time && f.Pid == otherConcrete.Pid && f.Tid == otherConcrete.Tid && f.Fd == otherConcrete.Fd && f.Dirfd == otherConcrete.Dirfd && f.Pathname == otherConcrete.Pathname && f.PathnameStatus == otherConcrete.PathnameStatus && f.Flags == otherConcrete.Flags && f.SchemaVersion == otherConcrete.SchemaVersion
}

func (f *FdPathEvent) GetEventType() EventType {
	return f.EventType
}

func (f *FdPathEvent) GetTraceId() TraceId {
	return f.TraceId
}

func (f *FdPathEvent) GetPid() uint32 {
	return f.Pid
}

func (f *FdPathEvent) GetTid() uint32 {
	return f.Tid
}

func (f *FdPathEvent) GetTime() uint64 {
	return f.Time
}

var poolOfFdPathEvents = sync.Pool{
	New: func() any { return &FdPathEvent{} },
}

func NewFdPathEvent(raw []byte) *FdPathEvent {
	if len(raw) != 300 && len(raw) != 304 {
		return nil
	}
	if binary.LittleEndian.Uint32(raw[296:300]) != FD_PATH_EVENT_SCHEMA_VERSION {
		return nil
	}
	if len(raw) < 300 {
		return nil
	}
	f := poolOfFdPathEvents.Get().(*FdPathEvent)
	f.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	f.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	f.Time = binary.LittleEndian.Uint64(raw[8:])
	f.Pid = binary.LittleEndian.Uint32(raw[16:])
	f.Tid = binary.LittleEndian.Uint32(raw[20:])
	f.Fd = int32(binary.LittleEndian.Uint32(raw[24:]))
	f.Dirfd = int32(binary.LittleEndian.Uint32(raw[28:]))
	copy(f.Pathname[:], raw[32:288])
	f.PathnameStatus = binary.LittleEndian.Uint32(raw[288:])
	f.Flags = binary.LittleEndian.Uint32(raw[292:])
	f.SchemaVersion = binary.LittleEndian.Uint32(raw[296:])
	return f
}

func (f *FdPathEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, f)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (f *FdPathEvent) Recycle() {
	poolOfFdPathEvents.Put(f)
}

type FcntlEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Fd        uint32
	Cmd       uint32
	Arg       uint64
}

func (f FcntlEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v Cmd:%v Arg:%v", f.EventType, f.TraceId, f.Time, f.Pid, f.Tid, f.Fd, f.Cmd, f.Arg)
}

func (f FcntlEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*FcntlEvent)
	if !ok {
		return false
	}
	return f.EventType == otherConcrete.EventType && f.TraceId == otherConcrete.TraceId && f.Time == otherConcrete.Time && f.Pid == otherConcrete.Pid && f.Tid == otherConcrete.Tid && f.Fd == otherConcrete.Fd && f.Cmd == otherConcrete.Cmd && f.Arg == otherConcrete.Arg
}

func (f *FcntlEvent) GetEventType() EventType {
	return f.EventType
}

func (f *FcntlEvent) GetTraceId() TraceId {
	return f.TraceId
}

func (f *FcntlEvent) GetPid() uint32 {
	return f.Pid
}

func (f *FcntlEvent) GetTid() uint32 {
	return f.Tid
}

func (f *FcntlEvent) GetTime() uint64 {
	return f.Time
}

var poolOfFcntlEvents = sync.Pool{
	New: func() any { return &FcntlEvent{} },
}

func NewFcntlEvent(raw []byte) *FcntlEvent {
	if len(raw) < 40 {
		return nil
	}
	f := poolOfFcntlEvents.Get().(*FcntlEvent)
	f.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	f.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	f.Time = binary.LittleEndian.Uint64(raw[8:])
	f.Pid = binary.LittleEndian.Uint32(raw[16:])
	f.Tid = binary.LittleEndian.Uint32(raw[20:])
	f.Fd = binary.LittleEndian.Uint32(raw[24:])
	f.Cmd = binary.LittleEndian.Uint32(raw[28:])
	f.Arg = binary.LittleEndian.Uint64(raw[32:])
	return f
}

func (f *FcntlEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, f)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (f *FcntlEvent) Recycle() {
	poolOfFcntlEvents.Put(f)
}

type Dup3Event struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Fd        int32
	Flags     int32
	FileIdent uint32
}

func (d Dup3Event) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v Flags:%v FileIdent:%v", d.EventType, d.TraceId, d.Time, d.Pid, d.Tid, d.Fd, d.Flags, d.FileIdent)
}

func (d Dup3Event) Equals(other any) bool {
	otherConcrete, ok := other.(*Dup3Event)
	if !ok {
		return false
	}
	return d.EventType == otherConcrete.EventType && d.TraceId == otherConcrete.TraceId && d.Time == otherConcrete.Time && d.Pid == otherConcrete.Pid && d.Tid == otherConcrete.Tid && d.Fd == otherConcrete.Fd && d.Flags == otherConcrete.Flags && d.FileIdent == otherConcrete.FileIdent
}

func (d *Dup3Event) GetEventType() EventType {
	return d.EventType
}

func (d *Dup3Event) GetTraceId() TraceId {
	return d.TraceId
}

func (d *Dup3Event) GetPid() uint32 {
	return d.Pid
}

func (d *Dup3Event) GetTid() uint32 {
	return d.Tid
}

func (d *Dup3Event) GetTime() uint64 {
	return d.Time
}

var poolOfDup3Events = sync.Pool{
	New: func() any { return &Dup3Event{} },
}

func NewDup3Event(raw []byte) *Dup3Event {
	if len(raw) < 36 {
		return nil
	}
	d := poolOfDup3Events.Get().(*Dup3Event)
	d.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	d.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	d.Time = binary.LittleEndian.Uint64(raw[8:])
	d.Pid = binary.LittleEndian.Uint32(raw[16:])
	d.Tid = binary.LittleEndian.Uint32(raw[20:])
	d.Fd = int32(binary.LittleEndian.Uint32(raw[24:]))
	d.Flags = int32(binary.LittleEndian.Uint32(raw[28:]))
	d.FileIdent = binary.LittleEndian.Uint32(raw[32:])
	return d
}

func (d *Dup3Event) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, d)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (d *Dup3Event) Recycle() {
	poolOfDup3Events.Put(d)
}

type OpenByHandleAtEvent struct {
	EventType    EventType
	TraceId      TraceId
	Time         uint64
	Pid          uint32
	Tid          uint32
	Flags        int32
	HandleStatus uint32
	HandleBytes  uint32
	HandleType   int32
	FHandle      [IOR_MAX_HANDLE_SZ]byte
}

func (o OpenByHandleAtEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Flags:%v HandleStatus:%v HandleBytes:%v HandleType:%v FHandle:%v", o.EventType, o.TraceId, o.Time, o.Pid, o.Tid, o.Flags, o.HandleStatus, o.HandleBytes, o.HandleType, hex.EncodeToString(o.FHandle[:]))
}

func (o OpenByHandleAtEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*OpenByHandleAtEvent)
	if !ok {
		return false
	}
	return o.EventType == otherConcrete.EventType && o.TraceId == otherConcrete.TraceId && o.Time == otherConcrete.Time && o.Pid == otherConcrete.Pid && o.Tid == otherConcrete.Tid && o.Flags == otherConcrete.Flags && o.HandleStatus == otherConcrete.HandleStatus && o.HandleBytes == otherConcrete.HandleBytes && o.HandleType == otherConcrete.HandleType && o.FHandle == otherConcrete.FHandle
}

func (o *OpenByHandleAtEvent) GetEventType() EventType {
	return o.EventType
}

func (o *OpenByHandleAtEvent) GetTraceId() TraceId {
	return o.TraceId
}

func (o *OpenByHandleAtEvent) GetPid() uint32 {
	return o.Pid
}

func (o *OpenByHandleAtEvent) GetTid() uint32 {
	return o.Tid
}

func (o *OpenByHandleAtEvent) GetTime() uint64 {
	return o.Time
}

var poolOfOpenByHandleAtEvents = sync.Pool{
	New: func() any { return &OpenByHandleAtEvent{} },
}

func NewOpenByHandleAtEvent(raw []byte) *OpenByHandleAtEvent {
	if len(raw) < 168 {
		return nil
	}
	o := poolOfOpenByHandleAtEvents.Get().(*OpenByHandleAtEvent)
	o.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	o.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	o.Time = binary.LittleEndian.Uint64(raw[8:])
	o.Pid = binary.LittleEndian.Uint32(raw[16:])
	o.Tid = binary.LittleEndian.Uint32(raw[20:])
	o.Flags = int32(binary.LittleEndian.Uint32(raw[24:]))
	o.HandleStatus = binary.LittleEndian.Uint32(raw[28:])
	o.HandleBytes = binary.LittleEndian.Uint32(raw[32:])
	o.HandleType = int32(binary.LittleEndian.Uint32(raw[36:]))
	copy(o.FHandle[:], raw[40:168])
	return o
}

func (o *OpenByHandleAtEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, o)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (o *OpenByHandleAtEvent) Recycle() {
	poolOfOpenByHandleAtEvents.Put(o)
}

type FileHandleEvent struct {
	EventType    EventType
	TraceId      TraceId
	Time         uint64
	Pid          uint32
	Tid          uint32
	Reserved     uint32
	HandleStatus uint32
	HandleBytes  uint32
	HandleType   int32
	FHandle      [IOR_MAX_HANDLE_SZ]byte
	EnterTime    uint64
}

func (f FileHandleEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Reserved:%v HandleStatus:%v HandleBytes:%v HandleType:%v FHandle:%v EnterTime:%v", f.EventType, f.TraceId, f.Time, f.Pid, f.Tid, f.Reserved, f.HandleStatus, f.HandleBytes, f.HandleType, hex.EncodeToString(f.FHandle[:]), f.EnterTime)
}

func (f FileHandleEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*FileHandleEvent)
	if !ok {
		return false
	}
	return f.EventType == otherConcrete.EventType && f.TraceId == otherConcrete.TraceId && f.Time == otherConcrete.Time && f.Pid == otherConcrete.Pid && f.Tid == otherConcrete.Tid && f.Reserved == otherConcrete.Reserved && f.HandleStatus == otherConcrete.HandleStatus && f.HandleBytes == otherConcrete.HandleBytes && f.HandleType == otherConcrete.HandleType && f.FHandle == otherConcrete.FHandle && f.EnterTime == otherConcrete.EnterTime
}

func (f *FileHandleEvent) GetEventType() EventType {
	return f.EventType
}

func (f *FileHandleEvent) GetTraceId() TraceId {
	return f.TraceId
}

func (f *FileHandleEvent) GetPid() uint32 {
	return f.Pid
}

func (f *FileHandleEvent) GetTid() uint32 {
	return f.Tid
}

func (f *FileHandleEvent) GetTime() uint64 {
	return f.Time
}

var poolOfFileHandleEvents = sync.Pool{
	New: func() any { return &FileHandleEvent{} },
}

func NewFileHandleEvent(raw []byte) *FileHandleEvent {
	if len(raw) < 176 {
		return nil
	}
	f := poolOfFileHandleEvents.Get().(*FileHandleEvent)
	f.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	f.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	f.Time = binary.LittleEndian.Uint64(raw[8:])
	f.Pid = binary.LittleEndian.Uint32(raw[16:])
	f.Tid = binary.LittleEndian.Uint32(raw[20:])
	f.Reserved = binary.LittleEndian.Uint32(raw[24:])
	f.HandleStatus = binary.LittleEndian.Uint32(raw[28:])
	f.HandleBytes = binary.LittleEndian.Uint32(raw[32:])
	f.HandleType = int32(binary.LittleEndian.Uint32(raw[36:]))
	copy(f.FHandle[:], raw[40:168])
	f.EnterTime = binary.LittleEndian.Uint64(raw[168:])
	return f
}

func (f *FileHandleEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, f)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (f *FileHandleEvent) Recycle() {
	poolOfFileHandleEvents.Put(f)
}

type RingFdsEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Opcode    uint32
	Status    uint32
	Count     uint32
	Reserved  uint32
	Updates   [IOR_RING_FDS_BYTES]byte
}

func (r RingFdsEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Opcode:%v Status:%v Count:%v Reserved:%v Updates:%v", r.EventType, r.TraceId, r.Time, r.Pid, r.Tid, r.Opcode, r.Status, r.Count, r.Reserved, hex.EncodeToString(r.Updates[:]))
}

func (r RingFdsEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*RingFdsEvent)
	if !ok {
		return false
	}
	return r.EventType == otherConcrete.EventType && r.TraceId == otherConcrete.TraceId && r.Time == otherConcrete.Time && r.Pid == otherConcrete.Pid && r.Tid == otherConcrete.Tid && r.Opcode == otherConcrete.Opcode && r.Status == otherConcrete.Status && r.Count == otherConcrete.Count && r.Reserved == otherConcrete.Reserved && r.Updates == otherConcrete.Updates
}

func (r *RingFdsEvent) GetEventType() EventType {
	return r.EventType
}

func (r *RingFdsEvent) GetTraceId() TraceId {
	return r.TraceId
}

func (r *RingFdsEvent) GetPid() uint32 {
	return r.Pid
}

func (r *RingFdsEvent) GetTid() uint32 {
	return r.Tid
}

func (r *RingFdsEvent) GetTime() uint64 {
	return r.Time
}

var poolOfRingFdsEvents = sync.Pool{
	New: func() any { return &RingFdsEvent{} },
}

func NewRingFdsEvent(raw []byte) *RingFdsEvent {
	if len(raw) < 296 {
		return nil
	}
	r := poolOfRingFdsEvents.Get().(*RingFdsEvent)
	r.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	r.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	r.Time = binary.LittleEndian.Uint64(raw[8:])
	r.Pid = binary.LittleEndian.Uint32(raw[16:])
	r.Tid = binary.LittleEndian.Uint32(raw[20:])
	r.Opcode = binary.LittleEndian.Uint32(raw[24:])
	r.Status = binary.LittleEndian.Uint32(raw[28:])
	r.Count = binary.LittleEndian.Uint32(raw[32:])
	r.Reserved = binary.LittleEndian.Uint32(raw[36:])
	copy(r.Updates[:], raw[40:296])
	return r
}

func (r *RingFdsEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, r)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (r *RingFdsEvent) Recycle() {
	poolOfRingFdsEvents.Put(r)
}

type FdNameEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Fd        int32
	FileIdent uint32
	NameLen   uint32
	Name      [IOR_FD_NAME_LENGTH]byte
}

func (f FdNameEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v FileIdent:%v NameLen:%v Name:%v", f.EventType, f.TraceId, f.Time, f.Pid, f.Tid, f.Fd, f.FileIdent, f.NameLen, StringValue(f.Name[:]))
}

func (f FdNameEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*FdNameEvent)
	if !ok {
		return false
	}
	return f.EventType == otherConcrete.EventType && f.TraceId == otherConcrete.TraceId && f.Time == otherConcrete.Time && f.Pid == otherConcrete.Pid && f.Tid == otherConcrete.Tid && f.Fd == otherConcrete.Fd && f.FileIdent == otherConcrete.FileIdent && f.NameLen == otherConcrete.NameLen && f.Name == otherConcrete.Name
}

func (f *FdNameEvent) GetEventType() EventType {
	return f.EventType
}

func (f *FdNameEvent) GetTraceId() TraceId {
	return f.TraceId
}

func (f *FdNameEvent) GetPid() uint32 {
	return f.Pid
}

func (f *FdNameEvent) GetTid() uint32 {
	return f.Tid
}

func (f *FdNameEvent) GetTime() uint64 {
	return f.Time
}

var poolOfFdNameEvents = sync.Pool{
	New: func() any { return &FdNameEvent{} },
}

func NewFdNameEvent(raw []byte) *FdNameEvent {
	if len(raw) < 104 {
		return nil
	}
	f := poolOfFdNameEvents.Get().(*FdNameEvent)
	f.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	f.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	f.Time = binary.LittleEndian.Uint64(raw[8:])
	f.Pid = binary.LittleEndian.Uint32(raw[16:])
	f.Tid = binary.LittleEndian.Uint32(raw[20:])
	f.Fd = int32(binary.LittleEndian.Uint32(raw[24:]))
	f.FileIdent = binary.LittleEndian.Uint32(raw[28:])
	f.NameLen = binary.LittleEndian.Uint32(raw[32:])
	copy(f.Name[:], raw[36:104])
	return f
}

func (f *FdNameEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, f)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (f *FdNameEvent) Recycle() {
	poolOfFdNameEvents.Put(f)
}

type SocketEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Family    int32
	Type      int32
	Protocol  int32
}

func (s SocketEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Family:%v Type:%v Protocol:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.Family, s.Type, s.Protocol)
}

func (s SocketEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*SocketEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.Family == otherConcrete.Family && s.Type == otherConcrete.Type && s.Protocol == otherConcrete.Protocol
}

func (s *SocketEvent) GetEventType() EventType {
	return s.EventType
}

func (s *SocketEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *SocketEvent) GetPid() uint32 {
	return s.Pid
}

func (s *SocketEvent) GetTid() uint32 {
	return s.Tid
}

func (s *SocketEvent) GetTime() uint64 {
	return s.Time
}

var poolOfSocketEvents = sync.Pool{
	New: func() any { return &SocketEvent{} },
}

func NewSocketEvent(raw []byte) *SocketEvent {
	if len(raw) < 36 {
		return nil
	}
	s := poolOfSocketEvents.Get().(*SocketEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.Family = int32(binary.LittleEndian.Uint32(raw[24:]))
	s.Type = int32(binary.LittleEndian.Uint32(raw[28:]))
	s.Protocol = int32(binary.LittleEndian.Uint32(raw[32:]))
	return s
}

func (s *SocketEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *SocketEvent) Recycle() {
	poolOfSocketEvents.Put(s)
}

type SocketpairEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Family    int32
	Type      int32
	Protocol  int32
	Sv0       int32
	Sv1       int32
	Ret       int64
}

func (s SocketpairEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Family:%v Type:%v Protocol:%v Sv0:%v Sv1:%v Ret:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.Family, s.Type, s.Protocol, s.Sv0, s.Sv1, s.Ret)
}

func (s SocketpairEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*SocketpairEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.Family == otherConcrete.Family && s.Type == otherConcrete.Type && s.Protocol == otherConcrete.Protocol && s.Sv0 == otherConcrete.Sv0 && s.Sv1 == otherConcrete.Sv1 && s.Ret == otherConcrete.Ret
}

func (s *SocketpairEvent) GetEventType() EventType {
	return s.EventType
}

func (s *SocketpairEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *SocketpairEvent) GetPid() uint32 {
	return s.Pid
}

func (s *SocketpairEvent) GetTid() uint32 {
	return s.Tid
}

func (s *SocketpairEvent) GetTime() uint64 {
	return s.Time
}

// GetRet returns the syscall return value carried by this event.
func (s *SocketpairEvent) GetRet() int64 {
	return s.Ret
}

var poolOfSocketpairEvents = sync.Pool{
	New: func() any { return &SocketpairEvent{} },
}

func NewSocketpairEvent(raw []byte) *SocketpairEvent {
	s := poolOfSocketpairEvents.Get().(*SocketpairEvent)
	if err := binary.Read(bytes.NewReader(raw), binary.LittleEndian, s); err != nil {
		*s = SocketpairEvent{}
		poolOfSocketpairEvents.Put(s)
		return nil
	}
	return s
}

func (s *SocketpairEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *SocketpairEvent) Recycle() {
	poolOfSocketpairEvents.Put(s)
}

type AcceptEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	Fd            int32
	Ret           int64
	Flags         int32
	SchemaVersion uint32
}

func (a AcceptEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v Ret:%v Flags:%v SchemaVersion:%v", a.EventType, a.TraceId, a.Time, a.Pid, a.Tid, a.Fd, a.Ret, a.Flags, a.SchemaVersion)
}

func (a AcceptEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*AcceptEvent)
	if !ok {
		return false
	}
	return a.EventType == otherConcrete.EventType && a.TraceId == otherConcrete.TraceId && a.Time == otherConcrete.Time && a.Pid == otherConcrete.Pid && a.Tid == otherConcrete.Tid && a.Fd == otherConcrete.Fd && a.Ret == otherConcrete.Ret && a.Flags == otherConcrete.Flags && a.SchemaVersion == otherConcrete.SchemaVersion
}

func (a *AcceptEvent) GetEventType() EventType {
	return a.EventType
}

func (a *AcceptEvent) GetTraceId() TraceId {
	return a.TraceId
}

func (a *AcceptEvent) GetPid() uint32 {
	return a.Pid
}

func (a *AcceptEvent) GetTid() uint32 {
	return a.Tid
}

func (a *AcceptEvent) GetTime() uint64 {
	return a.Time
}

// GetRet returns the syscall return value carried by this event.
func (a *AcceptEvent) GetRet() int64 {
	return a.Ret
}

var poolOfAcceptEvents = sync.Pool{
	New: func() any { return &AcceptEvent{} },
}

func NewAcceptEvent(raw []byte) *AcceptEvent {
	a := poolOfAcceptEvents.Get().(*AcceptEvent)
	if err := binary.Read(bytes.NewReader(raw), binary.LittleEndian, a); err != nil {
		*a = AcceptEvent{}
		poolOfAcceptEvents.Put(a)
		return nil
	}
	return a
}

func (a *AcceptEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, a)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *AcceptEvent) Recycle() {
	poolOfAcceptEvents.Put(a)
}

type PipeEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Flags     int32
	Fd0       int32
	Fd1       int32
	Ret       int64
}

func (p PipeEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Flags:%v Fd0:%v Fd1:%v Ret:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, p.Flags, p.Fd0, p.Fd1, p.Ret)
}

func (p PipeEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*PipeEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.Flags == otherConcrete.Flags && p.Fd0 == otherConcrete.Fd0 && p.Fd1 == otherConcrete.Fd1 && p.Ret == otherConcrete.Ret
}

func (p *PipeEvent) GetEventType() EventType {
	return p.EventType
}

func (p *PipeEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *PipeEvent) GetPid() uint32 {
	return p.Pid
}

func (p *PipeEvent) GetTid() uint32 {
	return p.Tid
}

func (p *PipeEvent) GetTime() uint64 {
	return p.Time
}

// GetRet returns the syscall return value carried by this event.
func (p *PipeEvent) GetRet() int64 {
	return p.Ret
}

var poolOfPipeEvents = sync.Pool{
	New: func() any { return &PipeEvent{} },
}

func NewPipeEvent(raw []byte) *PipeEvent {
	p := poolOfPipeEvents.Get().(*PipeEvent)
	if err := binary.Read(bytes.NewReader(raw), binary.LittleEndian, p); err != nil {
		*p = PipeEvent{}
		poolOfPipeEvents.Put(p)
		return nil
	}
	return p
}

func (p *PipeEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *PipeEvent) Recycle() {
	poolOfPipeEvents.Put(p)
}

type EventfdEvent struct {
	EventType      EventType
	TraceId        TraceId
	Time           uint64
	Pid            uint32
	Tid            uint32
	Flags          int32
	Ret            int64
	Fd             int32
	Filename       [MAX_FILENAME_LENGTH]byte
	FilenameStatus uint32
	SchemaVersion  uint32
}

func (e EventfdEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Flags:%v Ret:%v Fd:%v Filename:%v FilenameStatus:%v SchemaVersion:%v", e.EventType, e.TraceId, e.Time, e.Pid, e.Tid, e.Flags, e.Ret, e.Fd, StringValue(e.Filename[:]), e.FilenameStatus, e.SchemaVersion)
}

func (e EventfdEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*EventfdEvent)
	if !ok {
		return false
	}
	return e.EventType == otherConcrete.EventType && e.TraceId == otherConcrete.TraceId && e.Time == otherConcrete.Time && e.Pid == otherConcrete.Pid && e.Tid == otherConcrete.Tid && e.Flags == otherConcrete.Flags && e.Ret == otherConcrete.Ret && e.Fd == otherConcrete.Fd && e.Filename == otherConcrete.Filename && e.FilenameStatus == otherConcrete.FilenameStatus && e.SchemaVersion == otherConcrete.SchemaVersion
}

func (e *EventfdEvent) GetEventType() EventType {
	return e.EventType
}

func (e *EventfdEvent) GetTraceId() TraceId {
	return e.TraceId
}

func (e *EventfdEvent) GetPid() uint32 {
	return e.Pid
}

func (e *EventfdEvent) GetTid() uint32 {
	return e.Tid
}

func (e *EventfdEvent) GetTime() uint64 {
	return e.Time
}

// GetRet returns the syscall return value carried by this event.
func (e *EventfdEvent) GetRet() int64 {
	return e.Ret
}

var poolOfEventfdEvents = sync.Pool{
	New: func() any { return &EventfdEvent{} },
}

func NewEventfdEvent(raw []byte) *EventfdEvent {
	if len(raw) != 312 && len(raw) != 48 && len(raw) != 40 && len(raw) != 36 {
		return nil
	}
	e := poolOfEventfdEvents.Get().(*EventfdEvent)
	e.EventType = EventType(binary.LittleEndian.Uint32(raw[0:4]))
	e.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:8]))
	e.Time = binary.LittleEndian.Uint64(raw[8:16])
	e.Pid = binary.LittleEndian.Uint32(raw[16:20])
	e.Tid = binary.LittleEndian.Uint32(raw[20:24])
	e.Flags = int32(binary.LittleEndian.Uint32(raw[24:28]))
	e.Fd = -1
	e.Filename = [MAX_FILENAME_LENGTH]byte{}
	e.FilenameStatus = PATH_READ_NULL
	e.SchemaVersion = 0
	retOffset := 28
	if len(raw) >= 40 {
		retOffset = 32
	}
	e.Ret = int64(binary.LittleEndian.Uint64(raw[retOffset : retOffset+8]))
	if len(raw) == 48 || len(raw) == 312 {
		e.Fd = int32(binary.LittleEndian.Uint32(raw[40:44]))
	}
	if len(raw) == 312 {
		copy(e.Filename[:], raw[44:300])
		e.FilenameStatus = binary.LittleEndian.Uint32(raw[300:304])
		e.SchemaVersion = binary.LittleEndian.Uint32(raw[304:308])
		if e.SchemaVersion != EVENTFD_EVENT_SCHEMA_VERSION {
			e.Recycle()
			return nil
		}
	}
	return e
}

func (e *EventfdEvent) Bytes() ([]byte, error) {
	size := 48
	if e.EventType == ENTER_EVENTFD_NAME_EVENT || e.SchemaVersion != 0 {
		size = 312
	}
	raw := make([]byte, size)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(e.EventType))
	binary.LittleEndian.PutUint32(raw[4:8], uint32(e.TraceId))
	binary.LittleEndian.PutUint64(raw[8:16], e.Time)
	binary.LittleEndian.PutUint32(raw[16:20], e.Pid)
	binary.LittleEndian.PutUint32(raw[20:24], e.Tid)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(e.Flags))
	binary.LittleEndian.PutUint64(raw[32:40], uint64(e.Ret))
	binary.LittleEndian.PutUint32(raw[40:44], uint32(e.Fd))
	if len(raw) == 312 {
		copy(raw[44:300], e.Filename[:])
		binary.LittleEndian.PutUint32(raw[300:304], e.FilenameStatus)
		binary.LittleEndian.PutUint32(raw[304:308], e.SchemaVersion)
	}
	return raw, nil
}

func (e *EventfdEvent) Recycle() {
	poolOfEventfdEvents.Put(e)
}

type EventfdNameEvent struct {
	EventType      EventType
	TraceId        TraceId
	Time           uint64
	Pid            uint32
	Tid            uint32
	Flags          int32
	Ret            int64
	Fd             int32
	Filename       [MAX_FILENAME_LENGTH]byte
	FilenameStatus uint32
	SchemaVersion  uint32
}

func (e EventfdNameEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Flags:%v Ret:%v Fd:%v Filename:%v FilenameStatus:%v SchemaVersion:%v", e.EventType, e.TraceId, e.Time, e.Pid, e.Tid, e.Flags, e.Ret, e.Fd, StringValue(e.Filename[:]), e.FilenameStatus, e.SchemaVersion)
}

func (e EventfdNameEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*EventfdNameEvent)
	if !ok {
		return false
	}
	return e.EventType == otherConcrete.EventType && e.TraceId == otherConcrete.TraceId && e.Time == otherConcrete.Time && e.Pid == otherConcrete.Pid && e.Tid == otherConcrete.Tid && e.Flags == otherConcrete.Flags && e.Ret == otherConcrete.Ret && e.Fd == otherConcrete.Fd && e.Filename == otherConcrete.Filename && e.FilenameStatus == otherConcrete.FilenameStatus && e.SchemaVersion == otherConcrete.SchemaVersion
}

func (e *EventfdNameEvent) GetEventType() EventType {
	return e.EventType
}

func (e *EventfdNameEvent) GetTraceId() TraceId {
	return e.TraceId
}

func (e *EventfdNameEvent) GetPid() uint32 {
	return e.Pid
}

func (e *EventfdNameEvent) GetTid() uint32 {
	return e.Tid
}

func (e *EventfdNameEvent) GetTime() uint64 {
	return e.Time
}

// GetRet returns the syscall return value carried by this event.
func (e *EventfdNameEvent) GetRet() int64 {
	return e.Ret
}

var poolOfEventfdNameEvents = sync.Pool{
	New: func() any { return &EventfdNameEvent{} },
}

func NewEventfdNameEvent(raw []byte) *EventfdNameEvent {
	if len(raw) != 312 {
		return nil
	}
	e := poolOfEventfdNameEvents.Get().(*EventfdNameEvent)
	e.EventType = EventType(binary.LittleEndian.Uint32(raw[0:4]))
	e.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:8]))
	e.Time = binary.LittleEndian.Uint64(raw[8:16])
	e.Pid = binary.LittleEndian.Uint32(raw[16:20])
	e.Tid = binary.LittleEndian.Uint32(raw[20:24])
	e.Flags = int32(binary.LittleEndian.Uint32(raw[24:28]))
	e.Ret = int64(binary.LittleEndian.Uint64(raw[32:40]))
	e.Fd = int32(binary.LittleEndian.Uint32(raw[40:44]))
	copy(e.Filename[:], raw[44:300])
	e.FilenameStatus = binary.LittleEndian.Uint32(raw[300:304])
	e.SchemaVersion = binary.LittleEndian.Uint32(raw[304:308])
	if e.SchemaVersion != EVENTFD_NAME_EVENT_SCHEMA_VERSION {
		e.Recycle()
		return nil
	}
	return e
}

func (e *EventfdNameEvent) Bytes() ([]byte, error) {
	raw := make([]byte, 312)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(e.EventType))
	binary.LittleEndian.PutUint32(raw[4:8], uint32(e.TraceId))
	binary.LittleEndian.PutUint64(raw[8:16], e.Time)
	binary.LittleEndian.PutUint32(raw[16:20], e.Pid)
	binary.LittleEndian.PutUint32(raw[20:24], e.Tid)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(e.Flags))
	binary.LittleEndian.PutUint64(raw[32:40], uint64(e.Ret))
	binary.LittleEndian.PutUint32(raw[40:44], uint32(e.Fd))
	copy(raw[44:300], e.Filename[:])
	binary.LittleEndian.PutUint32(raw[300:304], e.FilenameStatus)
	binary.LittleEndian.PutUint32(raw[304:308], e.SchemaVersion)
	return raw, nil
}

func (e *EventfdNameEvent) Recycle() {
	poolOfEventfdNameEvents.Put(e)
}

type EpollCtlEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Epfd      int32
	Op        int32
	Fd        int32
	Events    uint32
}

func (e EpollCtlEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Epfd:%v Op:%v Fd:%v Events:%v", e.EventType, e.TraceId, e.Time, e.Pid, e.Tid, e.Epfd, e.Op, e.Fd, e.Events)
}

func (e EpollCtlEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*EpollCtlEvent)
	if !ok {
		return false
	}
	return e.EventType == otherConcrete.EventType && e.TraceId == otherConcrete.TraceId && e.Time == otherConcrete.Time && e.Pid == otherConcrete.Pid && e.Tid == otherConcrete.Tid && e.Epfd == otherConcrete.Epfd && e.Op == otherConcrete.Op && e.Fd == otherConcrete.Fd && e.Events == otherConcrete.Events
}

func (e *EpollCtlEvent) GetEventType() EventType {
	return e.EventType
}

func (e *EpollCtlEvent) GetTraceId() TraceId {
	return e.TraceId
}

func (e *EpollCtlEvent) GetPid() uint32 {
	return e.Pid
}

func (e *EpollCtlEvent) GetTid() uint32 {
	return e.Tid
}

func (e *EpollCtlEvent) GetTime() uint64 {
	return e.Time
}

var poolOfEpollCtlEvents = sync.Pool{
	New: func() any { return &EpollCtlEvent{} },
}

func NewEpollCtlEvent(raw []byte) *EpollCtlEvent {
	if len(raw) < 40 {
		return nil
	}
	e := poolOfEpollCtlEvents.Get().(*EpollCtlEvent)
	e.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	e.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	e.Time = binary.LittleEndian.Uint64(raw[8:])
	e.Pid = binary.LittleEndian.Uint32(raw[16:])
	e.Tid = binary.LittleEndian.Uint32(raw[20:])
	e.Epfd = int32(binary.LittleEndian.Uint32(raw[24:]))
	e.Op = int32(binary.LittleEndian.Uint32(raw[28:]))
	e.Fd = int32(binary.LittleEndian.Uint32(raw[32:]))
	e.Events = binary.LittleEndian.Uint32(raw[36:])
	return e
}

func (e *EpollCtlEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, e)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (e *EpollCtlEvent) Recycle() {
	poolOfEpollCtlEvents.Put(e)
}

type PollEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	Nfds          int32
	TimeoutNs     int64
	Fd            int32
	SchemaVersion uint32
}

func (p PollEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Nfds:%v TimeoutNs:%v Fd:%v SchemaVersion:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, p.Nfds, p.TimeoutNs, p.Fd, p.SchemaVersion)
}

func (p PollEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*PollEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.Nfds == otherConcrete.Nfds && p.TimeoutNs == otherConcrete.TimeoutNs && p.Fd == otherConcrete.Fd && p.SchemaVersion == otherConcrete.SchemaVersion
}

func (p *PollEvent) GetEventType() EventType {
	return p.EventType
}

func (p *PollEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *PollEvent) GetPid() uint32 {
	return p.Pid
}

func (p *PollEvent) GetTid() uint32 {
	return p.Tid
}

func (p *PollEvent) GetTime() uint64 {
	return p.Time
}

var poolOfPollEvents = sync.Pool{
	New: func() any { return &PollEvent{} },
}

func NewPollEvent(raw []byte) *PollEvent {
	p := poolOfPollEvents.Get().(*PollEvent)
	if err := binary.Read(bytes.NewReader(raw), binary.LittleEndian, p); err != nil {
		*p = PollEvent{}
		poolOfPollEvents.Put(p)
		return nil
	}
	return p
}

func (p *PollEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *PollEvent) Recycle() {
	poolOfPollEvents.Put(p)
}

type MemEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Addr      uint64
	Length    uint64
	Length2   uint64
	Flags     uint64
}

func (m MemEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Addr:%v Length:%v Length2:%v Flags:%v", m.EventType, m.TraceId, m.Time, m.Pid, m.Tid, m.Addr, m.Length, m.Length2, m.Flags)
}

func (m MemEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*MemEvent)
	if !ok {
		return false
	}
	return m.EventType == otherConcrete.EventType && m.TraceId == otherConcrete.TraceId && m.Time == otherConcrete.Time && m.Pid == otherConcrete.Pid && m.Tid == otherConcrete.Tid && m.Addr == otherConcrete.Addr && m.Length == otherConcrete.Length && m.Length2 == otherConcrete.Length2 && m.Flags == otherConcrete.Flags
}

func (m *MemEvent) GetEventType() EventType {
	return m.EventType
}

func (m *MemEvent) GetTraceId() TraceId {
	return m.TraceId
}

func (m *MemEvent) GetPid() uint32 {
	return m.Pid
}

func (m *MemEvent) GetTid() uint32 {
	return m.Tid
}

func (m *MemEvent) GetTime() uint64 {
	return m.Time
}

var poolOfMemEvents = sync.Pool{
	New: func() any { return &MemEvent{} },
}

func NewMemEvent(raw []byte) *MemEvent {
	if len(raw) < 56 {
		return nil
	}
	m := poolOfMemEvents.Get().(*MemEvent)
	m.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	m.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	m.Time = binary.LittleEndian.Uint64(raw[8:])
	m.Pid = binary.LittleEndian.Uint32(raw[16:])
	m.Tid = binary.LittleEndian.Uint32(raw[20:])
	m.Addr = binary.LittleEndian.Uint64(raw[24:])
	m.Length = binary.LittleEndian.Uint64(raw[32:])
	m.Length2 = binary.LittleEndian.Uint64(raw[40:])
	m.Flags = binary.LittleEndian.Uint64(raw[48:])
	return m
}

func (m *MemEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, m)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (m *MemEvent) Recycle() {
	poolOfMemEvents.Put(m)
}

type MmapEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Addr      uint64
	Length    uint64
	Prot      uint64
	Flags     uint64
	Fd        int32
}

func (m MmapEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Addr:%v Length:%v Prot:%v Flags:%v Fd:%v", m.EventType, m.TraceId, m.Time, m.Pid, m.Tid, m.Addr, m.Length, m.Prot, m.Flags, m.Fd)
}

func (m MmapEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*MmapEvent)
	if !ok {
		return false
	}
	return m.EventType == otherConcrete.EventType && m.TraceId == otherConcrete.TraceId && m.Time == otherConcrete.Time && m.Pid == otherConcrete.Pid && m.Tid == otherConcrete.Tid && m.Addr == otherConcrete.Addr && m.Length == otherConcrete.Length && m.Prot == otherConcrete.Prot && m.Flags == otherConcrete.Flags && m.Fd == otherConcrete.Fd
}

func (m *MmapEvent) GetEventType() EventType {
	return m.EventType
}

func (m *MmapEvent) GetTraceId() TraceId {
	return m.TraceId
}

func (m *MmapEvent) GetPid() uint32 {
	return m.Pid
}

func (m *MmapEvent) GetTid() uint32 {
	return m.Tid
}

func (m *MmapEvent) GetTime() uint64 {
	return m.Time
}

var poolOfMmapEvents = sync.Pool{
	New: func() any { return &MmapEvent{} },
}

func NewMmapEvent(raw []byte) *MmapEvent {
	if len(raw) < 60 {
		return nil
	}
	m := poolOfMmapEvents.Get().(*MmapEvent)
	m.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	m.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	m.Time = binary.LittleEndian.Uint64(raw[8:])
	m.Pid = binary.LittleEndian.Uint32(raw[16:])
	m.Tid = binary.LittleEndian.Uint32(raw[20:])
	m.Addr = binary.LittleEndian.Uint64(raw[24:])
	m.Length = binary.LittleEndian.Uint64(raw[32:])
	m.Prot = binary.LittleEndian.Uint64(raw[40:])
	m.Flags = binary.LittleEndian.Uint64(raw[48:])
	m.Fd = int32(binary.LittleEndian.Uint32(raw[56:]))
	return m
}

func (m *MmapEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, m)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (m *MmapEvent) Recycle() {
	poolOfMmapEvents.Put(m)
}

type SleepEvent struct {
	EventType   EventType
	TraceId     TraceId
	Time        uint64
	Pid         uint32
	Tid         uint32
	RequestedNs int64
}

func (s SleepEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v RequestedNs:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.RequestedNs)
}

func (s SleepEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*SleepEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.RequestedNs == otherConcrete.RequestedNs
}

func (s *SleepEvent) GetEventType() EventType {
	return s.EventType
}

func (s *SleepEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *SleepEvent) GetPid() uint32 {
	return s.Pid
}

func (s *SleepEvent) GetTid() uint32 {
	return s.Tid
}

func (s *SleepEvent) GetTime() uint64 {
	return s.Time
}

var poolOfSleepEvents = sync.Pool{
	New: func() any { return &SleepEvent{} },
}

func NewSleepEvent(raw []byte) *SleepEvent {
	if len(raw) < 32 {
		return nil
	}
	s := poolOfSleepEvents.Get().(*SleepEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.RequestedNs = int64(binary.LittleEndian.Uint64(raw[24:]))
	return s
}

func (s *SleepEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *SleepEvent) Recycle() {
	poolOfSleepEvents.Put(s)
}

type TwoFdEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	FdA           int32
	FdB           int32
	Extra         uint64
	SchemaVersion uint32
	Oldname       [MAX_FILENAME_LENGTH]byte
	Newname       [MAX_FILENAME_LENGTH]byte
	OldnameStatus uint32
	NewnameStatus uint32
}

func (t TwoFdEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v FdA:%v FdB:%v Extra:%v SchemaVersion:%v Oldname:%v Newname:%v OldnameStatus:%v NewnameStatus:%v", t.EventType, t.TraceId, t.Time, t.Pid, t.Tid, t.FdA, t.FdB, t.Extra, t.SchemaVersion, StringValue(t.Oldname[:]), StringValue(t.Newname[:]), t.OldnameStatus, t.NewnameStatus)
}

func (t TwoFdEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*TwoFdEvent)
	if !ok {
		return false
	}
	return t.EventType == otherConcrete.EventType && t.TraceId == otherConcrete.TraceId && t.Time == otherConcrete.Time && t.Pid == otherConcrete.Pid && t.Tid == otherConcrete.Tid && t.FdA == otherConcrete.FdA && t.FdB == otherConcrete.FdB && t.Extra == otherConcrete.Extra && t.SchemaVersion == otherConcrete.SchemaVersion && t.Oldname == otherConcrete.Oldname && t.Newname == otherConcrete.Newname && t.OldnameStatus == otherConcrete.OldnameStatus && t.NewnameStatus == otherConcrete.NewnameStatus
}

func (t *TwoFdEvent) GetEventType() EventType {
	return t.EventType
}

func (t *TwoFdEvent) GetTraceId() TraceId {
	return t.TraceId
}

func (t *TwoFdEvent) GetPid() uint32 {
	return t.Pid
}

func (t *TwoFdEvent) GetTid() uint32 {
	return t.Tid
}

func (t *TwoFdEvent) GetTime() uint64 {
	return t.Time
}

var poolOfTwoFdEvents = sync.Pool{
	New: func() any { return &TwoFdEvent{} },
}

func NewTwoFdEvent(raw []byte) *TwoFdEvent {
	if len(raw) != 568 && len(raw) != 564 && len(raw) != 48 && len(raw) != 44 && len(raw) != 40 {
		return nil
	}
	t := poolOfTwoFdEvents.Get().(*TwoFdEvent)
	t.EventType = EventType(binary.LittleEndian.Uint32(raw[0:4]))
	t.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:8]))
	t.Time = binary.LittleEndian.Uint64(raw[8:16])
	t.Pid = binary.LittleEndian.Uint32(raw[16:20])
	t.Tid = binary.LittleEndian.Uint32(raw[20:24])
	t.FdA = int32(binary.LittleEndian.Uint32(raw[24:28]))
	t.FdB = int32(binary.LittleEndian.Uint32(raw[28:32]))
	t.Extra = binary.LittleEndian.Uint64(raw[32:40])
	t.Oldname = [MAX_FILENAME_LENGTH]byte{}
	t.Newname = [MAX_FILENAME_LENGTH]byte{}
	t.OldnameStatus = PATH_READ_NULL
	t.NewnameStatus = PATH_READ_NULL
	t.SchemaVersion = 0
	if len(raw) != 40 {
		if len(raw) >= 564 {
			copy(t.Oldname[:], raw[40:296])
			copy(t.Newname[:], raw[296:552])
			t.OldnameStatus = binary.LittleEndian.Uint32(raw[552:556])
			t.NewnameStatus = binary.LittleEndian.Uint32(raw[556:560])
			t.SchemaVersion = binary.LittleEndian.Uint32(raw[560:564])
		} else {
			t.SchemaVersion = binary.LittleEndian.Uint32(raw[40:44])
		}
		if t.SchemaVersion != TWO_FD_EVENT_SCHEMA_VERSION && !(len(raw) >= 564 && t.SchemaVersion == TWO_FD_EVENT_PRE_KCMP_OWNER_SCHEMA_VERSION) {
			t.Recycle()
			return nil
		}
	}
	return t
}

func (t *TwoFdEvent) Bytes() ([]byte, error) {
	size := 48
	if t.EventType == ENTER_TWO_FD_NAMES_EVENT || t.SchemaVersion == TWO_FD_EVENT_PRE_KCMP_OWNER_SCHEMA_VERSION || t.OldnameStatus != PATH_READ_NULL || t.NewnameStatus != PATH_READ_NULL || t.Oldname != [MAX_FILENAME_LENGTH]byte{} || t.Newname != [MAX_FILENAME_LENGTH]byte{} {
		size = 568
	}
	raw := make([]byte, size)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(t.EventType))
	binary.LittleEndian.PutUint32(raw[4:8], uint32(t.TraceId))
	binary.LittleEndian.PutUint64(raw[8:16], t.Time)
	binary.LittleEndian.PutUint32(raw[16:20], t.Pid)
	binary.LittleEndian.PutUint32(raw[20:24], t.Tid)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(t.FdA))
	binary.LittleEndian.PutUint32(raw[28:32], uint32(t.FdB))
	binary.LittleEndian.PutUint64(raw[32:40], t.Extra)
	if len(raw) == 568 {
		copy(raw[40:296], t.Oldname[:])
		copy(raw[296:552], t.Newname[:])
		binary.LittleEndian.PutUint32(raw[552:556], t.OldnameStatus)
		binary.LittleEndian.PutUint32(raw[556:560], t.NewnameStatus)
		binary.LittleEndian.PutUint32(raw[560:564], t.SchemaVersion)
	} else {
		binary.LittleEndian.PutUint32(raw[40:44], t.SchemaVersion)
	}
	return raw, nil
}

func (t *TwoFdEvent) Recycle() {
	poolOfTwoFdEvents.Put(t)
}

type TwoFdNamesEvent struct {
	EventType     EventType
	TraceId       TraceId
	Time          uint64
	Pid           uint32
	Tid           uint32
	FdA           int32
	FdB           int32
	Extra         uint64
	Oldname       [MAX_FILENAME_LENGTH]byte
	Newname       [MAX_FILENAME_LENGTH]byte
	OldnameStatus uint32
	NewnameStatus uint32
	SchemaVersion uint32
}

func (t TwoFdNamesEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v FdA:%v FdB:%v Extra:%v Oldname:%v Newname:%v OldnameStatus:%v NewnameStatus:%v SchemaVersion:%v", t.EventType, t.TraceId, t.Time, t.Pid, t.Tid, t.FdA, t.FdB, t.Extra, StringValue(t.Oldname[:]), StringValue(t.Newname[:]), t.OldnameStatus, t.NewnameStatus, t.SchemaVersion)
}

func (t TwoFdNamesEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*TwoFdNamesEvent)
	if !ok {
		return false
	}
	return t.EventType == otherConcrete.EventType && t.TraceId == otherConcrete.TraceId && t.Time == otherConcrete.Time && t.Pid == otherConcrete.Pid && t.Tid == otherConcrete.Tid && t.FdA == otherConcrete.FdA && t.FdB == otherConcrete.FdB && t.Extra == otherConcrete.Extra && t.Oldname == otherConcrete.Oldname && t.Newname == otherConcrete.Newname && t.OldnameStatus == otherConcrete.OldnameStatus && t.NewnameStatus == otherConcrete.NewnameStatus && t.SchemaVersion == otherConcrete.SchemaVersion
}

func (t *TwoFdNamesEvent) GetEventType() EventType {
	return t.EventType
}

func (t *TwoFdNamesEvent) GetTraceId() TraceId {
	return t.TraceId
}

func (t *TwoFdNamesEvent) GetPid() uint32 {
	return t.Pid
}

func (t *TwoFdNamesEvent) GetTid() uint32 {
	return t.Tid
}

func (t *TwoFdNamesEvent) GetTime() uint64 {
	return t.Time
}

var poolOfTwoFdNamesEvents = sync.Pool{
	New: func() any { return &TwoFdNamesEvent{} },
}

func NewTwoFdNamesEvent(raw []byte) *TwoFdNamesEvent {
	if len(raw) != 568 && len(raw) != 564 {
		return nil
	}
	t := poolOfTwoFdNamesEvents.Get().(*TwoFdNamesEvent)
	t.EventType = EventType(binary.LittleEndian.Uint32(raw[0:4]))
	t.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:8]))
	t.Time = binary.LittleEndian.Uint64(raw[8:16])
	t.Pid = binary.LittleEndian.Uint32(raw[16:20])
	t.Tid = binary.LittleEndian.Uint32(raw[20:24])
	t.FdA = int32(binary.LittleEndian.Uint32(raw[24:28]))
	t.FdB = int32(binary.LittleEndian.Uint32(raw[28:32]))
	t.Extra = binary.LittleEndian.Uint64(raw[32:40])
	copy(t.Oldname[:], raw[40:296])
	copy(t.Newname[:], raw[296:552])
	t.OldnameStatus = binary.LittleEndian.Uint32(raw[552:556])
	t.NewnameStatus = binary.LittleEndian.Uint32(raw[556:560])
	t.SchemaVersion = binary.LittleEndian.Uint32(raw[560:564])
	if t.SchemaVersion != TWO_FD_EVENT_SCHEMA_VERSION && t.SchemaVersion != TWO_FD_EVENT_PRE_KCMP_OWNER_SCHEMA_VERSION {
		t.Recycle()
		return nil
	}
	return t
}

func (t *TwoFdNamesEvent) Bytes() ([]byte, error) {
	raw := make([]byte, 568)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(t.EventType))
	binary.LittleEndian.PutUint32(raw[4:8], uint32(t.TraceId))
	binary.LittleEndian.PutUint64(raw[8:16], t.Time)
	binary.LittleEndian.PutUint32(raw[16:20], t.Pid)
	binary.LittleEndian.PutUint32(raw[20:24], t.Tid)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(t.FdA))
	binary.LittleEndian.PutUint32(raw[28:32], uint32(t.FdB))
	binary.LittleEndian.PutUint64(raw[32:40], t.Extra)
	copy(raw[40:296], t.Oldname[:])
	copy(raw[296:552], t.Newname[:])
	binary.LittleEndian.PutUint32(raw[552:556], t.OldnameStatus)
	binary.LittleEndian.PutUint32(raw[556:560], t.NewnameStatus)
	binary.LittleEndian.PutUint32(raw[560:564], t.SchemaVersion)
	return raw, nil
}

func (t *TwoFdNamesEvent) Recycle() {
	poolOfTwoFdNamesEvents.Put(t)
}

type BpfEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Cmd       uint32
}

func (b BpfEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Cmd:%v", b.EventType, b.TraceId, b.Time, b.Pid, b.Tid, b.Cmd)
}

func (b BpfEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*BpfEvent)
	if !ok {
		return false
	}
	return b.EventType == otherConcrete.EventType && b.TraceId == otherConcrete.TraceId && b.Time == otherConcrete.Time && b.Pid == otherConcrete.Pid && b.Tid == otherConcrete.Tid && b.Cmd == otherConcrete.Cmd
}

func (b *BpfEvent) GetEventType() EventType {
	return b.EventType
}

func (b *BpfEvent) GetTraceId() TraceId {
	return b.TraceId
}

func (b *BpfEvent) GetPid() uint32 {
	return b.Pid
}

func (b *BpfEvent) GetTid() uint32 {
	return b.Tid
}

func (b *BpfEvent) GetTime() uint64 {
	return b.Time
}

var poolOfBpfEvents = sync.Pool{
	New: func() any { return &BpfEvent{} },
}

func NewBpfEvent(raw []byte) *BpfEvent {
	if len(raw) < 28 {
		return nil
	}
	b := poolOfBpfEvents.Get().(*BpfEvent)
	b.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	b.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	b.Time = binary.LittleEndian.Uint64(raw[8:])
	b.Pid = binary.LittleEndian.Uint32(raw[16:])
	b.Tid = binary.LittleEndian.Uint32(raw[20:])
	b.Cmd = binary.LittleEndian.Uint32(raw[24:])
	return b
}

func (b *BpfEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, b)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (b *BpfEvent) Recycle() {
	poolOfBpfEvents.Put(b)
}

type KeyctlEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Option    int32
	KeySerial int32
	Value     uint64
}

func (k KeyctlEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Option:%v KeySerial:%v Value:%v", k.EventType, k.TraceId, k.Time, k.Pid, k.Tid, k.Option, k.KeySerial, k.Value)
}

func (k KeyctlEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*KeyctlEvent)
	if !ok {
		return false
	}
	return k.EventType == otherConcrete.EventType && k.TraceId == otherConcrete.TraceId && k.Time == otherConcrete.Time && k.Pid == otherConcrete.Pid && k.Tid == otherConcrete.Tid && k.Option == otherConcrete.Option && k.KeySerial == otherConcrete.KeySerial && k.Value == otherConcrete.Value
}

func (k *KeyctlEvent) GetEventType() EventType {
	return k.EventType
}

func (k *KeyctlEvent) GetTraceId() TraceId {
	return k.TraceId
}

func (k *KeyctlEvent) GetPid() uint32 {
	return k.Pid
}

func (k *KeyctlEvent) GetTid() uint32 {
	return k.Tid
}

func (k *KeyctlEvent) GetTime() uint64 {
	return k.Time
}

var poolOfKeyctlEvents = sync.Pool{
	New: func() any { return &KeyctlEvent{} },
}

func NewKeyctlEvent(raw []byte) *KeyctlEvent {
	if len(raw) < 40 {
		return nil
	}
	k := poolOfKeyctlEvents.Get().(*KeyctlEvent)
	k.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	k.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	k.Time = binary.LittleEndian.Uint64(raw[8:])
	k.Pid = binary.LittleEndian.Uint32(raw[16:])
	k.Tid = binary.LittleEndian.Uint32(raw[20:])
	k.Option = int32(binary.LittleEndian.Uint32(raw[24:]))
	k.KeySerial = int32(binary.LittleEndian.Uint32(raw[28:]))
	k.Value = binary.LittleEndian.Uint64(raw[32:])
	return k
}

func (k *KeyctlEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, k)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (k *KeyctlEvent) Recycle() {
	poolOfKeyctlEvents.Put(k)
}

type PtraceEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Request   int64
	TargetPid int32
	Pad       int32
	Data      uint64
}

func (p PtraceEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Request:%v TargetPid:%v Pad:%v Data:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, p.Request, p.TargetPid, p.Pad, p.Data)
}

func (p PtraceEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*PtraceEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.Request == otherConcrete.Request && p.TargetPid == otherConcrete.TargetPid && p.Pad == otherConcrete.Pad && p.Data == otherConcrete.Data
}

func (p *PtraceEvent) GetEventType() EventType {
	return p.EventType
}

func (p *PtraceEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *PtraceEvent) GetPid() uint32 {
	return p.Pid
}

func (p *PtraceEvent) GetTid() uint32 {
	return p.Tid
}

func (p *PtraceEvent) GetTime() uint64 {
	return p.Time
}

var poolOfPtraceEvents = sync.Pool{
	New: func() any { return &PtraceEvent{} },
}

func NewPtraceEvent(raw []byte) *PtraceEvent {
	if len(raw) < 48 {
		return nil
	}
	p := poolOfPtraceEvents.Get().(*PtraceEvent)
	p.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	p.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	p.Time = binary.LittleEndian.Uint64(raw[8:])
	p.Pid = binary.LittleEndian.Uint32(raw[16:])
	p.Tid = binary.LittleEndian.Uint32(raw[20:])
	p.Request = int64(binary.LittleEndian.Uint64(raw[24:]))
	p.TargetPid = int32(binary.LittleEndian.Uint32(raw[32:]))
	p.Pad = int32(binary.LittleEndian.Uint32(raw[36:]))
	p.Data = binary.LittleEndian.Uint64(raw[40:])
	return p
}

func (p *PtraceEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *PtraceEvent) Recycle() {
	poolOfPtraceEvents.Put(p)
}

type PerfOpenEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	AttrType  uint32
	AttrSize  uint32
	Config    uint64
	TargetPid int32
	Cpu       int32
	GroupFd   int32
	Flags     uint32
}

func (p PerfOpenEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v AttrType:%v AttrSize:%v Config:%v TargetPid:%v Cpu:%v GroupFd:%v Flags:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, p.AttrType, p.AttrSize, p.Config, p.TargetPid, p.Cpu, p.GroupFd, p.Flags)
}

func (p PerfOpenEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*PerfOpenEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.AttrType == otherConcrete.AttrType && p.AttrSize == otherConcrete.AttrSize && p.Config == otherConcrete.Config && p.TargetPid == otherConcrete.TargetPid && p.Cpu == otherConcrete.Cpu && p.GroupFd == otherConcrete.GroupFd && p.Flags == otherConcrete.Flags
}

func (p *PerfOpenEvent) GetEventType() EventType {
	return p.EventType
}

func (p *PerfOpenEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *PerfOpenEvent) GetPid() uint32 {
	return p.Pid
}

func (p *PerfOpenEvent) GetTid() uint32 {
	return p.Tid
}

func (p *PerfOpenEvent) GetTime() uint64 {
	return p.Time
}

var poolOfPerfOpenEvents = sync.Pool{
	New: func() any { return &PerfOpenEvent{} },
}

func NewPerfOpenEvent(raw []byte) *PerfOpenEvent {
	if len(raw) < 56 {
		return nil
	}
	p := poolOfPerfOpenEvents.Get().(*PerfOpenEvent)
	p.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	p.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	p.Time = binary.LittleEndian.Uint64(raw[8:])
	p.Pid = binary.LittleEndian.Uint32(raw[16:])
	p.Tid = binary.LittleEndian.Uint32(raw[20:])
	p.AttrType = binary.LittleEndian.Uint32(raw[24:])
	p.AttrSize = binary.LittleEndian.Uint32(raw[28:])
	p.Config = binary.LittleEndian.Uint64(raw[32:])
	p.TargetPid = int32(binary.LittleEndian.Uint32(raw[40:]))
	p.Cpu = int32(binary.LittleEndian.Uint32(raw[44:]))
	p.GroupFd = int32(binary.LittleEndian.Uint32(raw[48:]))
	p.Flags = binary.LittleEndian.Uint32(raw[52:])
	return p
}

func (p *PerfOpenEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *PerfOpenEvent) Recycle() {
	poolOfPerfOpenEvents.Put(p)
}

type ProcessExecEvent struct {
	EventType    EventType
	TraceId      TraceId
	Time         uint64
	Pid          uint32
	Tid          uint32
	Comm         [MAX_PROGNAME_LENGTH]byte
	OldTid       uint32
	ExitUntraced uint32
	LeaderStart  uint64
}

func (p ProcessExecEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Comm:%v OldTid:%v ExitUntraced:%v LeaderStart:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, StringValue(p.Comm[:]), p.OldTid, p.ExitUntraced, p.LeaderStart)
}

func (p ProcessExecEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*ProcessExecEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.Comm == otherConcrete.Comm && p.OldTid == otherConcrete.OldTid && p.ExitUntraced == otherConcrete.ExitUntraced && p.LeaderStart == otherConcrete.LeaderStart
}

func (p *ProcessExecEvent) GetEventType() EventType {
	return p.EventType
}

func (p *ProcessExecEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *ProcessExecEvent) GetPid() uint32 {
	return p.Pid
}

func (p *ProcessExecEvent) GetTid() uint32 {
	return p.Tid
}

func (p *ProcessExecEvent) GetTime() uint64 {
	return p.Time
}

var poolOfProcessExecEvents = sync.Pool{
	New: func() any { return &ProcessExecEvent{} },
}

func NewProcessExecEvent(raw []byte) *ProcessExecEvent {
	if len(raw) < 56 {
		return nil
	}
	p := poolOfProcessExecEvents.Get().(*ProcessExecEvent)
	p.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	p.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	p.Time = binary.LittleEndian.Uint64(raw[8:])
	p.Pid = binary.LittleEndian.Uint32(raw[16:])
	p.Tid = binary.LittleEndian.Uint32(raw[20:])
	copy(p.Comm[:], raw[24:40])
	p.OldTid = binary.LittleEndian.Uint32(raw[40:])
	p.ExitUntraced = binary.LittleEndian.Uint32(raw[44:])
	p.LeaderStart = binary.LittleEndian.Uint64(raw[48:])
	return p
}

func (p *ProcessExecEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *ProcessExecEvent) Recycle() {
	poolOfProcessExecEvents.Put(p)
}

type ProcessExitEvent struct {
	EventType   EventType
	TraceId     TraceId
	Time        uint64
	Pid         uint32
	Tid         uint32
	GroupDead   uint32
	ExitFlags   uint32
	LeaderStart uint64
}

func (p ProcessExitEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v GroupDead:%v ExitFlags:%v LeaderStart:%v", p.EventType, p.TraceId, p.Time, p.Pid, p.Tid, p.GroupDead, p.ExitFlags, p.LeaderStart)
}

func (p ProcessExitEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*ProcessExitEvent)
	if !ok {
		return false
	}
	return p.EventType == otherConcrete.EventType && p.TraceId == otherConcrete.TraceId && p.Time == otherConcrete.Time && p.Pid == otherConcrete.Pid && p.Tid == otherConcrete.Tid && p.GroupDead == otherConcrete.GroupDead && p.ExitFlags == otherConcrete.ExitFlags && p.LeaderStart == otherConcrete.LeaderStart
}

func (p *ProcessExitEvent) GetEventType() EventType {
	return p.EventType
}

func (p *ProcessExitEvent) GetTraceId() TraceId {
	return p.TraceId
}

func (p *ProcessExitEvent) GetPid() uint32 {
	return p.Pid
}

func (p *ProcessExitEvent) GetTid() uint32 {
	return p.Tid
}

func (p *ProcessExitEvent) GetTime() uint64 {
	return p.Time
}

var poolOfProcessExitEvents = sync.Pool{
	New: func() any { return &ProcessExitEvent{} },
}

func NewProcessExitEvent(raw []byte) *ProcessExitEvent {
	if len(raw) < 40 {
		return nil
	}
	p := poolOfProcessExitEvents.Get().(*ProcessExitEvent)
	p.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	p.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	p.Time = binary.LittleEndian.Uint64(raw[8:])
	p.Pid = binary.LittleEndian.Uint32(raw[16:])
	p.Tid = binary.LittleEndian.Uint32(raw[20:])
	p.GroupDead = binary.LittleEndian.Uint32(raw[24:])
	p.ExitFlags = binary.LittleEndian.Uint32(raw[28:])
	p.LeaderStart = binary.LittleEndian.Uint64(raw[32:])
	return p
}

func (p *ProcessExitEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, p)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *ProcessExitEvent) Recycle() {
	poolOfProcessExitEvents.Put(p)
}

type TaskNewtaskEvent struct {
	EventType    EventType
	TraceId      TraceId
	Time         uint64
	Pid          uint32
	Tid          uint32
	Comm         [MAX_PROGNAME_LENGTH]byte
	CloneFlags   uint64
	CreatorPid   uint32
	ScopeFlags   uint32
	CreatorStart uint64
}

func (t TaskNewtaskEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Comm:%v CloneFlags:%v CreatorPid:%v ScopeFlags:%v CreatorStart:%v", t.EventType, t.TraceId, t.Time, t.Pid, t.Tid, StringValue(t.Comm[:]), t.CloneFlags, t.CreatorPid, t.ScopeFlags, t.CreatorStart)
}

func (t TaskNewtaskEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*TaskNewtaskEvent)
	if !ok {
		return false
	}
	return t.EventType == otherConcrete.EventType && t.TraceId == otherConcrete.TraceId && t.Time == otherConcrete.Time && t.Pid == otherConcrete.Pid && t.Tid == otherConcrete.Tid && t.Comm == otherConcrete.Comm && t.CloneFlags == otherConcrete.CloneFlags && t.CreatorPid == otherConcrete.CreatorPid && t.ScopeFlags == otherConcrete.ScopeFlags && t.CreatorStart == otherConcrete.CreatorStart
}

func (t *TaskNewtaskEvent) GetEventType() EventType {
	return t.EventType
}

func (t *TaskNewtaskEvent) GetTraceId() TraceId {
	return t.TraceId
}

func (t *TaskNewtaskEvent) GetPid() uint32 {
	return t.Pid
}

func (t *TaskNewtaskEvent) GetTid() uint32 {
	return t.Tid
}

func (t *TaskNewtaskEvent) GetTime() uint64 {
	return t.Time
}

var poolOfTaskNewtaskEvents = sync.Pool{
	New: func() any { return &TaskNewtaskEvent{} },
}

func NewTaskNewtaskEvent(raw []byte) *TaskNewtaskEvent {
	if len(raw) < 64 {
		return nil
	}
	t := poolOfTaskNewtaskEvents.Get().(*TaskNewtaskEvent)
	t.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	t.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	t.Time = binary.LittleEndian.Uint64(raw[8:])
	t.Pid = binary.LittleEndian.Uint32(raw[16:])
	t.Tid = binary.LittleEndian.Uint32(raw[20:])
	copy(t.Comm[:], raw[24:40])
	t.CloneFlags = binary.LittleEndian.Uint64(raw[40:])
	t.CreatorPid = binary.LittleEndian.Uint32(raw[48:])
	t.ScopeFlags = binary.LittleEndian.Uint32(raw[52:])
	t.CreatorStart = binary.LittleEndian.Uint64(raw[56:])
	return t
}

func (t *TaskNewtaskEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, t)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (t *TaskNewtaskEvent) Recycle() {
	poolOfTaskNewtaskEvents.Put(t)
}

type TaskRenameEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Comm      [MAX_PROGNAME_LENGTH]byte
}

func (t TaskRenameEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Comm:%v", t.EventType, t.TraceId, t.Time, t.Pid, t.Tid, StringValue(t.Comm[:]))
}

func (t TaskRenameEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*TaskRenameEvent)
	if !ok {
		return false
	}
	return t.EventType == otherConcrete.EventType && t.TraceId == otherConcrete.TraceId && t.Time == otherConcrete.Time && t.Pid == otherConcrete.Pid && t.Tid == otherConcrete.Tid && t.Comm == otherConcrete.Comm
}

func (t *TaskRenameEvent) GetEventType() EventType {
	return t.EventType
}

func (t *TaskRenameEvent) GetTraceId() TraceId {
	return t.TraceId
}

func (t *TaskRenameEvent) GetPid() uint32 {
	return t.Pid
}

func (t *TaskRenameEvent) GetTid() uint32 {
	return t.Tid
}

func (t *TaskRenameEvent) GetTime() uint64 {
	return t.Time
}

var poolOfTaskRenameEvents = sync.Pool{
	New: func() any { return &TaskRenameEvent{} },
}

func NewTaskRenameEvent(raw []byte) *TaskRenameEvent {
	if len(raw) < 40 {
		return nil
	}
	t := poolOfTaskRenameEvents.Get().(*TaskRenameEvent)
	t.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	t.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	t.Time = binary.LittleEndian.Uint64(raw[8:])
	t.Pid = binary.LittleEndian.Uint32(raw[16:])
	t.Tid = binary.LittleEndian.Uint32(raw[20:])
	copy(t.Comm[:], raw[24:40])
	return t
}

func (t *TaskRenameEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, t)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (t *TaskRenameEvent) Recycle() {
	poolOfTaskRenameEvents.Put(t)
}

type SyscallRestartEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Phase     uint32
	SaRestart uint32
}

func (s SyscallRestartEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Phase:%v SaRestart:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.Phase, s.SaRestart)
}

func (s SyscallRestartEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*SyscallRestartEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.Phase == otherConcrete.Phase && s.SaRestart == otherConcrete.SaRestart
}

func (s *SyscallRestartEvent) GetEventType() EventType {
	return s.EventType
}

func (s *SyscallRestartEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *SyscallRestartEvent) GetPid() uint32 {
	return s.Pid
}

func (s *SyscallRestartEvent) GetTid() uint32 {
	return s.Tid
}

func (s *SyscallRestartEvent) GetTime() uint64 {
	return s.Time
}

var poolOfSyscallRestartEvents = sync.Pool{
	New: func() any { return &SyscallRestartEvent{} },
}

func NewSyscallRestartEvent(raw []byte) *SyscallRestartEvent {
	if len(raw) < 32 {
		return nil
	}
	s := poolOfSyscallRestartEvents.Get().(*SyscallRestartEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.Phase = binary.LittleEndian.Uint32(raw[24:])
	s.SaRestart = binary.LittleEndian.Uint32(raw[28:])
	return s
}

func (s *SyscallRestartEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *SyscallRestartEvent) Recycle() {
	poolOfSyscallRestartEvents.Put(s)
}

type TcpStateEvent struct {
	EventType     EventType
	SchemaVersion uint32
	Time          uint64
	Sk            uint64
	Pid           uint32
	Fd            int32
	Oldstate      int32
	Newstate      int32
	Family        uint32
	Sport         uint32
	Dport         uint32
	SeqStatus     uint32
	Saddr         [TCP_ADDR_LEN]byte
	Daddr         [TCP_ADDR_LEN]byte
	SndUna        uint32
	RcvNxt        uint32
	BytesAcked    uint64
	BytesReceived uint64
	Netns         uint32
	Reserved      uint32
	OwnerStart    uint64
}

func (t TcpStateEvent) String() string {
	return fmt.Sprintf("EventType:%v SchemaVersion:%v Time:%v Sk:%v Pid:%v Fd:%v Oldstate:%v Newstate:%v Family:%v Sport:%v Dport:%v SeqStatus:%v Saddr:%v Daddr:%v SndUna:%v RcvNxt:%v BytesAcked:%v BytesReceived:%v Netns:%v Reserved:%v OwnerStart:%v", t.EventType, t.SchemaVersion, t.Time, t.Sk, t.Pid, t.Fd, t.Oldstate, t.Newstate, t.Family, t.Sport, t.Dport, t.SeqStatus, hex.EncodeToString(t.Saddr[:]), hex.EncodeToString(t.Daddr[:]), t.SndUna, t.RcvNxt, t.BytesAcked, t.BytesReceived, t.Netns, t.Reserved, t.OwnerStart)
}

func (t TcpStateEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*TcpStateEvent)
	if !ok {
		return false
	}
	return t.EventType == otherConcrete.EventType && t.SchemaVersion == otherConcrete.SchemaVersion && t.Time == otherConcrete.Time && t.Sk == otherConcrete.Sk && t.Pid == otherConcrete.Pid && t.Fd == otherConcrete.Fd && t.Oldstate == otherConcrete.Oldstate && t.Newstate == otherConcrete.Newstate && t.Family == otherConcrete.Family && t.Sport == otherConcrete.Sport && t.Dport == otherConcrete.Dport && t.SeqStatus == otherConcrete.SeqStatus && t.Saddr == otherConcrete.Saddr && t.Daddr == otherConcrete.Daddr && t.SndUna == otherConcrete.SndUna && t.RcvNxt == otherConcrete.RcvNxt && t.BytesAcked == otherConcrete.BytesAcked && t.BytesReceived == otherConcrete.BytesReceived && t.Netns == otherConcrete.Netns && t.Reserved == otherConcrete.Reserved && t.OwnerStart == otherConcrete.OwnerStart
}

func (t *TcpStateEvent) GetEventType() EventType {
	return t.EventType
}

func (t *TcpStateEvent) GetPid() uint32 {
	return t.Pid
}

func (t *TcpStateEvent) GetTime() uint64 {
	return t.Time
}

var poolOfTcpStateEvents = sync.Pool{
	New: func() any { return &TcpStateEvent{} },
}

func NewTcpStateEvent(raw []byte) *TcpStateEvent {
	if len(raw) < 128 {
		return nil
	}
	t := poolOfTcpStateEvents.Get().(*TcpStateEvent)
	t.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	t.SchemaVersion = binary.LittleEndian.Uint32(raw[4:])
	t.Time = binary.LittleEndian.Uint64(raw[8:])
	t.Sk = binary.LittleEndian.Uint64(raw[16:])
	t.Pid = binary.LittleEndian.Uint32(raw[24:])
	t.Fd = int32(binary.LittleEndian.Uint32(raw[28:]))
	t.Oldstate = int32(binary.LittleEndian.Uint32(raw[32:]))
	t.Newstate = int32(binary.LittleEndian.Uint32(raw[36:]))
	t.Family = binary.LittleEndian.Uint32(raw[40:])
	t.Sport = binary.LittleEndian.Uint32(raw[44:])
	t.Dport = binary.LittleEndian.Uint32(raw[48:])
	t.SeqStatus = binary.LittleEndian.Uint32(raw[52:])
	copy(t.Saddr[:], raw[56:72])
	copy(t.Daddr[:], raw[72:88])
	t.SndUna = binary.LittleEndian.Uint32(raw[88:])
	t.RcvNxt = binary.LittleEndian.Uint32(raw[92:])
	t.BytesAcked = binary.LittleEndian.Uint64(raw[96:])
	t.BytesReceived = binary.LittleEndian.Uint64(raw[104:])
	t.Netns = binary.LittleEndian.Uint32(raw[112:])
	t.Reserved = binary.LittleEndian.Uint32(raw[116:])
	t.OwnerStart = binary.LittleEndian.Uint64(raw[120:])
	return t
}

func (t *TcpStateEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, t)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (t *TcpStateEvent) Recycle() {
	poolOfTcpStateEvents.Put(t)
}

type ExecArgvEvent struct {
	EventType   EventType
	TraceId     TraceId
	Time        uint64
	Pid         uint32
	Tid         uint32
	ArgvLen     uint32
	ArgvTotal   uint32
	Exe         [MAX_FILENAME_LENGTH]byte
	Argv        [MAX_ARGV_LENGTH]byte
	LeaderStart uint64
}

func (e ExecArgvEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v ArgvLen:%v ArgvTotal:%v Exe:%v Argv:%v LeaderStart:%v", e.EventType, e.TraceId, e.Time, e.Pid, e.Tid, e.ArgvLen, e.ArgvTotal, StringValue(e.Exe[:]), StringValue(e.Argv[:]), e.LeaderStart)
}

func (e ExecArgvEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*ExecArgvEvent)
	if !ok {
		return false
	}
	return e.EventType == otherConcrete.EventType && e.TraceId == otherConcrete.TraceId && e.Time == otherConcrete.Time && e.Pid == otherConcrete.Pid && e.Tid == otherConcrete.Tid && e.ArgvLen == otherConcrete.ArgvLen && e.ArgvTotal == otherConcrete.ArgvTotal && e.Exe == otherConcrete.Exe && e.Argv == otherConcrete.Argv && e.LeaderStart == otherConcrete.LeaderStart
}

func (e *ExecArgvEvent) GetEventType() EventType {
	return e.EventType
}

func (e *ExecArgvEvent) GetTraceId() TraceId {
	return e.TraceId
}

func (e *ExecArgvEvent) GetPid() uint32 {
	return e.Pid
}

func (e *ExecArgvEvent) GetTid() uint32 {
	return e.Tid
}

func (e *ExecArgvEvent) GetTime() uint64 {
	return e.Time
}

var poolOfExecArgvEvents = sync.Pool{
	New: func() any { return &ExecArgvEvent{} },
}

func NewExecArgvEvent(raw []byte) *ExecArgvEvent {
	if len(raw) < 1320 {
		return nil
	}
	e := poolOfExecArgvEvents.Get().(*ExecArgvEvent)
	e.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	e.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	e.Time = binary.LittleEndian.Uint64(raw[8:])
	e.Pid = binary.LittleEndian.Uint32(raw[16:])
	e.Tid = binary.LittleEndian.Uint32(raw[20:])
	e.ArgvLen = binary.LittleEndian.Uint32(raw[24:])
	e.ArgvTotal = binary.LittleEndian.Uint32(raw[28:])
	copy(e.Exe[:], raw[32:288])
	copy(e.Argv[:], raw[288:1312])
	e.LeaderStart = binary.LittleEndian.Uint64(raw[1312:])
	return e
}

func (e *ExecArgvEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, e)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (e *ExecArgvEvent) Recycle() {
	poolOfExecArgvEvents.Put(e)
}

type SockAddrEvent struct {
	EventType  EventType
	TraceId    TraceId
	Time       uint64
	Pid        uint32
	Tid        uint32
	Fd         int32
	Family     uint32
	SockType   uint32
	LocalPort  uint32
	RemotePort uint32
	ArgFamily  uint32
	ArgPort    uint32
	PathKind   uint32
	Sk         uint64
	Peer       uint64
	LocalAddr  [TCP_ADDR_LEN]byte
	RemoteAddr [TCP_ADDR_LEN]byte
	ArgAddr    [TCP_ADDR_LEN]byte
	Path       [SOCK_ADDR_PATH_LENGTH]byte
	Reserved   uint32
}

func (s SockAddrEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Fd:%v Family:%v SockType:%v LocalPort:%v RemotePort:%v ArgFamily:%v ArgPort:%v PathKind:%v Sk:%v Peer:%v LocalAddr:%v RemoteAddr:%v ArgAddr:%v Path:%v Reserved:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.Fd, s.Family, s.SockType, s.LocalPort, s.RemotePort, s.ArgFamily, s.ArgPort, s.PathKind, s.Sk, s.Peer, hex.EncodeToString(s.LocalAddr[:]), hex.EncodeToString(s.RemoteAddr[:]), hex.EncodeToString(s.ArgAddr[:]), StringValue(s.Path[:]), s.Reserved)
}

func (s SockAddrEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*SockAddrEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.Fd == otherConcrete.Fd && s.Family == otherConcrete.Family && s.SockType == otherConcrete.SockType && s.LocalPort == otherConcrete.LocalPort && s.RemotePort == otherConcrete.RemotePort && s.ArgFamily == otherConcrete.ArgFamily && s.ArgPort == otherConcrete.ArgPort && s.PathKind == otherConcrete.PathKind && s.Sk == otherConcrete.Sk && s.Peer == otherConcrete.Peer && s.LocalAddr == otherConcrete.LocalAddr && s.RemoteAddr == otherConcrete.RemoteAddr && s.ArgAddr == otherConcrete.ArgAddr && s.Path == otherConcrete.Path && s.Reserved == otherConcrete.Reserved
}

func (s *SockAddrEvent) GetEventType() EventType {
	return s.EventType
}

func (s *SockAddrEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *SockAddrEvent) GetPid() uint32 {
	return s.Pid
}

func (s *SockAddrEvent) GetTid() uint32 {
	return s.Tid
}

func (s *SockAddrEvent) GetTime() uint64 {
	return s.Time
}

var poolOfSockAddrEvents = sync.Pool{
	New: func() any { return &SockAddrEvent{} },
}

func NewSockAddrEvent(raw []byte) *SockAddrEvent {
	if len(raw) < 232 {
		return nil
	}
	s := poolOfSockAddrEvents.Get().(*SockAddrEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.Fd = int32(binary.LittleEndian.Uint32(raw[24:]))
	s.Family = binary.LittleEndian.Uint32(raw[28:])
	s.SockType = binary.LittleEndian.Uint32(raw[32:])
	s.LocalPort = binary.LittleEndian.Uint32(raw[36:])
	s.RemotePort = binary.LittleEndian.Uint32(raw[40:])
	s.ArgFamily = binary.LittleEndian.Uint32(raw[44:])
	s.ArgPort = binary.LittleEndian.Uint32(raw[48:])
	s.PathKind = binary.LittleEndian.Uint32(raw[52:])
	s.Sk = binary.LittleEndian.Uint64(raw[56:])
	s.Peer = binary.LittleEndian.Uint64(raw[64:])
	copy(s.LocalAddr[:], raw[72:88])
	copy(s.RemoteAddr[:], raw[88:104])
	copy(s.ArgAddr[:], raw[104:120])
	copy(s.Path[:], raw[120:228])
	s.Reserved = binary.LittleEndian.Uint32(raw[228:])
	return s
}

func (s *SockAddrEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *SockAddrEvent) Recycle() {
	poolOfSockAddrEvents.Put(s)
}

type SignalEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	TargetPid uint32
	TargetTid uint32
	Sig       int32
	Result    int32
	Group     uint32
	Scope     uint32
}

func (s SignalEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v TargetPid:%v TargetTid:%v Sig:%v Result:%v Group:%v Scope:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.TargetPid, s.TargetTid, s.Sig, s.Result, s.Group, s.Scope)
}

func (s SignalEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*SignalEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.TargetPid == otherConcrete.TargetPid && s.TargetTid == otherConcrete.TargetTid && s.Sig == otherConcrete.Sig && s.Result == otherConcrete.Result && s.Group == otherConcrete.Group && s.Scope == otherConcrete.Scope
}

func (s *SignalEvent) GetEventType() EventType {
	return s.EventType
}

func (s *SignalEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *SignalEvent) GetPid() uint32 {
	return s.Pid
}

func (s *SignalEvent) GetTid() uint32 {
	return s.Tid
}

func (s *SignalEvent) GetTime() uint64 {
	return s.Time
}

var poolOfSignalEvents = sync.Pool{
	New: func() any { return &SignalEvent{} },
}

func NewSignalEvent(raw []byte) *SignalEvent {
	if len(raw) < 48 {
		return nil
	}
	s := poolOfSignalEvents.Get().(*SignalEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.TargetPid = binary.LittleEndian.Uint32(raw[24:])
	s.TargetTid = binary.LittleEndian.Uint32(raw[28:])
	s.Sig = int32(binary.LittleEndian.Uint32(raw[32:]))
	s.Result = int32(binary.LittleEndian.Uint32(raw[36:]))
	s.Group = binary.LittleEndian.Uint32(raw[40:])
	s.Scope = binary.LittleEndian.Uint32(raw[44:])
	return s
}

func (s *SignalEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *SignalEvent) Recycle() {
	poolOfSignalEvents.Put(s)
}

type RwAggregateEvent struct {
	EventType  EventType
	TraceId    TraceId
	Time       uint64
	EndTime    uint64
	TotalBytes uint64
	LatencyNs  uint64
	Pid        uint32
	Tid        uint32
	Fd         int32
	FileIdent  uint32
	Count      uint32
	Reserved   uint32
}

func (r RwAggregateEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v EndTime:%v TotalBytes:%v LatencyNs:%v Pid:%v Tid:%v Fd:%v FileIdent:%v Count:%v Reserved:%v", r.EventType, r.TraceId, r.Time, r.EndTime, r.TotalBytes, r.LatencyNs, r.Pid, r.Tid, r.Fd, r.FileIdent, r.Count, r.Reserved)
}

func (r RwAggregateEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*RwAggregateEvent)
	if !ok {
		return false
	}
	return r.EventType == otherConcrete.EventType && r.TraceId == otherConcrete.TraceId && r.Time == otherConcrete.Time && r.EndTime == otherConcrete.EndTime && r.TotalBytes == otherConcrete.TotalBytes && r.LatencyNs == otherConcrete.LatencyNs && r.Pid == otherConcrete.Pid && r.Tid == otherConcrete.Tid && r.Fd == otherConcrete.Fd && r.FileIdent == otherConcrete.FileIdent && r.Count == otherConcrete.Count && r.Reserved == otherConcrete.Reserved
}

func (r *RwAggregateEvent) GetEventType() EventType {
	return r.EventType
}

func (r *RwAggregateEvent) GetTraceId() TraceId {
	return r.TraceId
}

func (r *RwAggregateEvent) GetPid() uint32 {
	return r.Pid
}

func (r *RwAggregateEvent) GetTid() uint32 {
	return r.Tid
}

func (r *RwAggregateEvent) GetTime() uint64 {
	return r.Time
}

var poolOfRwAggregateEvents = sync.Pool{
	New: func() any { return &RwAggregateEvent{} },
}

func NewRwAggregateEvent(raw []byte) *RwAggregateEvent {
	if len(raw) < 64 {
		return nil
	}
	r := poolOfRwAggregateEvents.Get().(*RwAggregateEvent)
	r.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	r.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	r.Time = binary.LittleEndian.Uint64(raw[8:])
	r.EndTime = binary.LittleEndian.Uint64(raw[16:])
	r.TotalBytes = binary.LittleEndian.Uint64(raw[24:])
	r.LatencyNs = binary.LittleEndian.Uint64(raw[32:])
	r.Pid = binary.LittleEndian.Uint32(raw[40:])
	r.Tid = binary.LittleEndian.Uint32(raw[44:])
	r.Fd = int32(binary.LittleEndian.Uint32(raw[48:]))
	r.FileIdent = binary.LittleEndian.Uint32(raw[52:])
	r.Count = binary.LittleEndian.Uint32(raw[56:])
	r.Reserved = binary.LittleEndian.Uint32(raw[60:])
	return r
}

func (r *RwAggregateEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, r)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (r *RwAggregateEvent) Recycle() {
	poolOfRwAggregateEvents.Put(r)
}

type StackEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	StackId   int32
	Reserved  uint32
	Image     uint64
}

func (s StackEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v StackId:%v Reserved:%v Image:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.StackId, s.Reserved, s.Image)
}

func (s StackEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*StackEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.StackId == otherConcrete.StackId && s.Reserved == otherConcrete.Reserved && s.Image == otherConcrete.Image
}

func (s *StackEvent) GetEventType() EventType {
	return s.EventType
}

func (s *StackEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *StackEvent) GetPid() uint32 {
	return s.Pid
}

func (s *StackEvent) GetTid() uint32 {
	return s.Tid
}

func (s *StackEvent) GetTime() uint64 {
	return s.Time
}

var poolOfStackEvents = sync.Pool{
	New: func() any { return &StackEvent{} },
}

func NewStackEvent(raw []byte) *StackEvent {
	if len(raw) < 40 {
		return nil
	}
	s := poolOfStackEvents.Get().(*StackEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.StackId = int32(binary.LittleEndian.Uint32(raw[24:]))
	s.Reserved = binary.LittleEndian.Uint32(raw[28:])
	s.Image = binary.LittleEndian.Uint64(raw[32:])
	return s
}

func (s *StackEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *StackEvent) Recycle() {
	poolOfStackEvents.Put(s)
}

type StackInlineEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	StackId   int32
	Nr        uint32
	Image     uint64
	Ips       [IORMESH_STACK_DEPTH]uint64
}

func (s StackInlineEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v StackId:%v Nr:%v Image:%v Ips:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.StackId, s.Nr, s.Image, s.Ips)
}

func (s StackInlineEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*StackInlineEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.StackId == otherConcrete.StackId && s.Nr == otherConcrete.Nr && s.Image == otherConcrete.Image && s.Ips == otherConcrete.Ips
}

func (s *StackInlineEvent) GetEventType() EventType {
	return s.EventType
}

func (s *StackInlineEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *StackInlineEvent) GetPid() uint32 {
	return s.Pid
}

func (s *StackInlineEvent) GetTid() uint32 {
	return s.Tid
}

func (s *StackInlineEvent) GetTime() uint64 {
	return s.Time
}

var poolOfStackInlineEvents = sync.Pool{
	New: func() any { return &StackInlineEvent{} },
}

func NewStackInlineEvent(raw []byte) *StackInlineEvent {
	if len(raw) < 552 {
		return nil
	}
	s := poolOfStackInlineEvents.Get().(*StackInlineEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.StackId = int32(binary.LittleEndian.Uint32(raw[24:]))
	s.Nr = binary.LittleEndian.Uint32(raw[28:])
	s.Image = binary.LittleEndian.Uint64(raw[32:])
	for i := range s.Ips {
		s.Ips[i] = binary.LittleEndian.Uint64(raw[40+i*8:])
	}
	return s
}

func (s *StackInlineEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *StackInlineEvent) Recycle() {
	poolOfStackInlineEvents.Put(s)
}

type StackCopyEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Len       uint32
	Reserved  uint32
	Image     uint64
	Regs      [16]uint64
	Stack     [IORMESH_STACK_COPY]byte
}

func (s StackCopyEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Len:%v Reserved:%v Image:%v Regs:%v Stack:%v", s.EventType, s.TraceId, s.Time, s.Pid, s.Tid, s.Len, s.Reserved, s.Image, s.Regs, hex.EncodeToString(s.Stack[:]))
}

func (s StackCopyEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*StackCopyEvent)
	if !ok {
		return false
	}
	return s.EventType == otherConcrete.EventType && s.TraceId == otherConcrete.TraceId && s.Time == otherConcrete.Time && s.Pid == otherConcrete.Pid && s.Tid == otherConcrete.Tid && s.Len == otherConcrete.Len && s.Reserved == otherConcrete.Reserved && s.Image == otherConcrete.Image && s.Regs == otherConcrete.Regs && s.Stack == otherConcrete.Stack
}

func (s *StackCopyEvent) GetEventType() EventType {
	return s.EventType
}

func (s *StackCopyEvent) GetTraceId() TraceId {
	return s.TraceId
}

func (s *StackCopyEvent) GetPid() uint32 {
	return s.Pid
}

func (s *StackCopyEvent) GetTid() uint32 {
	return s.Tid
}

func (s *StackCopyEvent) GetTime() uint64 {
	return s.Time
}

var poolOfStackCopyEvents = sync.Pool{
	New: func() any { return &StackCopyEvent{} },
}

func NewStackCopyEvent(raw []byte) *StackCopyEvent {
	if len(raw) < 8360 {
		return nil
	}
	s := poolOfStackCopyEvents.Get().(*StackCopyEvent)
	s.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	s.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	s.Time = binary.LittleEndian.Uint64(raw[8:])
	s.Pid = binary.LittleEndian.Uint32(raw[16:])
	s.Tid = binary.LittleEndian.Uint32(raw[20:])
	s.Len = binary.LittleEndian.Uint32(raw[24:])
	s.Reserved = binary.LittleEndian.Uint32(raw[28:])
	s.Image = binary.LittleEndian.Uint64(raw[32:])
	for i := range s.Regs {
		s.Regs[i] = binary.LittleEndian.Uint64(raw[40+i*8:])
	}
	copy(s.Stack[:], raw[168:8360])
	return s
}

func (s *StackCopyEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, s)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *StackCopyEvent) Recycle() {
	poolOfStackCopyEvents.Put(s)
}

type LangStackEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Lang      uint32
	Minor     uint32
	Nr        uint32
	Reserved  uint32
	Image     uint64
	Ip        uint64
	Id        [IORMESH_STACK_DEPTH]uint64
	Pos       [IORMESH_STACK_DEPTH]int32
}

func (l LangStackEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Lang:%v Minor:%v Nr:%v Reserved:%v Image:%v Ip:%v Id:%v Pos:%v", l.EventType, l.TraceId, l.Time, l.Pid, l.Tid, l.Lang, l.Minor, l.Nr, l.Reserved, l.Image, l.Ip, l.Id, l.Pos)
}

func (l LangStackEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*LangStackEvent)
	if !ok {
		return false
	}
	return l.EventType == otherConcrete.EventType && l.TraceId == otherConcrete.TraceId && l.Time == otherConcrete.Time && l.Pid == otherConcrete.Pid && l.Tid == otherConcrete.Tid && l.Lang == otherConcrete.Lang && l.Minor == otherConcrete.Minor && l.Nr == otherConcrete.Nr && l.Reserved == otherConcrete.Reserved && l.Image == otherConcrete.Image && l.Ip == otherConcrete.Ip && l.Id == otherConcrete.Id && l.Pos == otherConcrete.Pos
}

func (l *LangStackEvent) GetEventType() EventType {
	return l.EventType
}

func (l *LangStackEvent) GetTraceId() TraceId {
	return l.TraceId
}

func (l *LangStackEvent) GetPid() uint32 {
	return l.Pid
}

func (l *LangStackEvent) GetTid() uint32 {
	return l.Tid
}

func (l *LangStackEvent) GetTime() uint64 {
	return l.Time
}

var poolOfLangStackEvents = sync.Pool{
	New: func() any { return &LangStackEvent{} },
}

func NewLangStackEvent(raw []byte) *LangStackEvent {
	if len(raw) < 824 {
		return nil
	}
	l := poolOfLangStackEvents.Get().(*LangStackEvent)
	l.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	l.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	l.Time = binary.LittleEndian.Uint64(raw[8:])
	l.Pid = binary.LittleEndian.Uint32(raw[16:])
	l.Tid = binary.LittleEndian.Uint32(raw[20:])
	l.Lang = binary.LittleEndian.Uint32(raw[24:])
	l.Minor = binary.LittleEndian.Uint32(raw[28:])
	l.Nr = binary.LittleEndian.Uint32(raw[32:])
	l.Reserved = binary.LittleEndian.Uint32(raw[36:])
	l.Image = binary.LittleEndian.Uint64(raw[40:])
	l.Ip = binary.LittleEndian.Uint64(raw[48:])
	for i := range l.Id {
		l.Id[i] = binary.LittleEndian.Uint64(raw[56+i*8:])
	}
	for i := range l.Pos {
		l.Pos[i] = int32(binary.LittleEndian.Uint32(raw[568+i*4:]))
	}
	return l
}

func (l *LangStackEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, l)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (l *LangStackEvent) Recycle() {
	poolOfLangStackEvents.Put(l)
}

type LangCodeEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Id        uint64
	Image     uint64
	FirstLine int32
	TableLen  uint32
	NameKind  uint32
	NameLen   uint32
	FileKind  uint32
	FileLen   uint32
	Name      [IORMESH_LANG_NAME]byte
	File      [IORMESH_LANG_FILE]byte
}

func (l LangCodeEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Id:%v Image:%v FirstLine:%v TableLen:%v NameKind:%v NameLen:%v FileKind:%v FileLen:%v Name:%v File:%v", l.EventType, l.TraceId, l.Time, l.Pid, l.Tid, l.Id, l.Image, l.FirstLine, l.TableLen, l.NameKind, l.NameLen, l.FileKind, l.FileLen, hex.EncodeToString(l.Name[:]), hex.EncodeToString(l.File[:]))
}

func (l LangCodeEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*LangCodeEvent)
	if !ok {
		return false
	}
	return l.EventType == otherConcrete.EventType && l.TraceId == otherConcrete.TraceId && l.Time == otherConcrete.Time && l.Pid == otherConcrete.Pid && l.Tid == otherConcrete.Tid && l.Id == otherConcrete.Id && l.Image == otherConcrete.Image && l.FirstLine == otherConcrete.FirstLine && l.TableLen == otherConcrete.TableLen && l.NameKind == otherConcrete.NameKind && l.NameLen == otherConcrete.NameLen && l.FileKind == otherConcrete.FileKind && l.FileLen == otherConcrete.FileLen && l.Name == otherConcrete.Name && l.File == otherConcrete.File
}

func (l *LangCodeEvent) GetEventType() EventType {
	return l.EventType
}

func (l *LangCodeEvent) GetTraceId() TraceId {
	return l.TraceId
}

func (l *LangCodeEvent) GetPid() uint32 {
	return l.Pid
}

func (l *LangCodeEvent) GetTid() uint32 {
	return l.Tid
}

func (l *LangCodeEvent) GetTime() uint64 {
	return l.Time
}

var poolOfLangCodeEvents = sync.Pool{
	New: func() any { return &LangCodeEvent{} },
}

func NewLangCodeEvent(raw []byte) *LangCodeEvent {
	if len(raw) < 448 {
		return nil
	}
	l := poolOfLangCodeEvents.Get().(*LangCodeEvent)
	l.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	l.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	l.Time = binary.LittleEndian.Uint64(raw[8:])
	l.Pid = binary.LittleEndian.Uint32(raw[16:])
	l.Tid = binary.LittleEndian.Uint32(raw[20:])
	l.Id = binary.LittleEndian.Uint64(raw[24:])
	l.Image = binary.LittleEndian.Uint64(raw[32:])
	l.FirstLine = int32(binary.LittleEndian.Uint32(raw[40:]))
	l.TableLen = binary.LittleEndian.Uint32(raw[44:])
	l.NameKind = binary.LittleEndian.Uint32(raw[48:])
	l.NameLen = binary.LittleEndian.Uint32(raw[52:])
	l.FileKind = binary.LittleEndian.Uint32(raw[56:])
	l.FileLen = binary.LittleEndian.Uint32(raw[60:])
	copy(l.Name[:], raw[64:192])
	copy(l.File[:], raw[192:448])
	return l
}

func (l *LangCodeEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, l)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (l *LangCodeEvent) Recycle() {
	poolOfLangCodeEvents.Put(l)
}

type LangTableEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Id        uint64
	Image     uint64
	Offset    uint32
	Len       uint32
	Table     [IORMESH_LANG_TABLE]byte
}

func (l LangTableEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Id:%v Image:%v Offset:%v Len:%v Table:%v", l.EventType, l.TraceId, l.Time, l.Pid, l.Tid, l.Id, l.Image, l.Offset, l.Len, hex.EncodeToString(l.Table[:]))
}

func (l LangTableEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*LangTableEvent)
	if !ok {
		return false
	}
	return l.EventType == otherConcrete.EventType && l.TraceId == otherConcrete.TraceId && l.Time == otherConcrete.Time && l.Pid == otherConcrete.Pid && l.Tid == otherConcrete.Tid && l.Id == otherConcrete.Id && l.Image == otherConcrete.Image && l.Offset == otherConcrete.Offset && l.Len == otherConcrete.Len && l.Table == otherConcrete.Table
}

func (l *LangTableEvent) GetEventType() EventType {
	return l.EventType
}

func (l *LangTableEvent) GetTraceId() TraceId {
	return l.TraceId
}

func (l *LangTableEvent) GetPid() uint32 {
	return l.Pid
}

func (l *LangTableEvent) GetTid() uint32 {
	return l.Tid
}

func (l *LangTableEvent) GetTime() uint64 {
	return l.Time
}

var poolOfLangTableEvents = sync.Pool{
	New: func() any { return &LangTableEvent{} },
}

func NewLangTableEvent(raw []byte) *LangTableEvent {
	if len(raw) < 4144 {
		return nil
	}
	l := poolOfLangTableEvents.Get().(*LangTableEvent)
	l.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	l.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	l.Time = binary.LittleEndian.Uint64(raw[8:])
	l.Pid = binary.LittleEndian.Uint32(raw[16:])
	l.Tid = binary.LittleEndian.Uint32(raw[20:])
	l.Id = binary.LittleEndian.Uint64(raw[24:])
	l.Image = binary.LittleEndian.Uint64(raw[32:])
	l.Offset = binary.LittleEndian.Uint32(raw[40:])
	l.Len = binary.LittleEndian.Uint32(raw[44:])
	copy(l.Table[:], raw[48:4144])
	return l
}

func (l *LangTableEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, l)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (l *LangTableEvent) Recycle() {
	poolOfLangTableEvents.Put(l)
}

type BashStackEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Nr        uint32
	Line      int32
	Image     uint64
	Ip        uint64
	Func      [IORMESH_BASH_FUNCS]byte
	File      [IORMESH_BASH_FILES]byte
	Lineno    [IORMESH_BASH_LINES]byte
	Script    [IORMESH_BASH_FILE]byte
}

func (b BashStackEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Nr:%v Line:%v Image:%v Ip:%v Func:%v File:%v Lineno:%v Script:%v", b.EventType, b.TraceId, b.Time, b.Pid, b.Tid, b.Nr, b.Line, b.Image, b.Ip, hex.EncodeToString(b.Func[:]), hex.EncodeToString(b.File[:]), hex.EncodeToString(b.Lineno[:]), hex.EncodeToString(b.Script[:]))
}

func (b BashStackEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*BashStackEvent)
	if !ok {
		return false
	}
	return b.EventType == otherConcrete.EventType && b.TraceId == otherConcrete.TraceId && b.Time == otherConcrete.Time && b.Pid == otherConcrete.Pid && b.Tid == otherConcrete.Tid && b.Nr == otherConcrete.Nr && b.Line == otherConcrete.Line && b.Image == otherConcrete.Image && b.Ip == otherConcrete.Ip && b.Func == otherConcrete.Func && b.File == otherConcrete.File && b.Lineno == otherConcrete.Lineno && b.Script == otherConcrete.Script
}

func (b *BashStackEvent) GetEventType() EventType {
	return b.EventType
}

func (b *BashStackEvent) GetTraceId() TraceId {
	return b.TraceId
}

func (b *BashStackEvent) GetPid() uint32 {
	return b.Pid
}

func (b *BashStackEvent) GetTid() uint32 {
	return b.Tid
}

func (b *BashStackEvent) GetTime() uint64 {
	return b.Time
}

var poolOfBashStackEvents = sync.Pool{
	New: func() any { return &BashStackEvent{} },
}

func NewBashStackEvent(raw []byte) *BashStackEvent {
	if len(raw) < 4592 {
		return nil
	}
	b := poolOfBashStackEvents.Get().(*BashStackEvent)
	b.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	b.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	b.Time = binary.LittleEndian.Uint64(raw[8:])
	b.Pid = binary.LittleEndian.Uint32(raw[16:])
	b.Tid = binary.LittleEndian.Uint32(raw[20:])
	b.Nr = binary.LittleEndian.Uint32(raw[24:])
	b.Line = int32(binary.LittleEndian.Uint32(raw[28:]))
	b.Image = binary.LittleEndian.Uint64(raw[32:])
	b.Ip = binary.LittleEndian.Uint64(raw[40:])
	copy(b.Func[:], raw[48:1072])
	copy(b.File[:], raw[1072:4144])
	copy(b.Lineno[:], raw[4144:4400])
	copy(b.Script[:], raw[4400:4592])
	return b
}

func (b *BashStackEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, b)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (b *BashStackEvent) Recycle() {
	poolOfBashStackEvents.Put(b)
}

type LangExeEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Ino       uint64
	Dev       uint64
	Size      uint64
	Image     uint64
}

func (l LangExeEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Ino:%v Dev:%v Size:%v Image:%v", l.EventType, l.TraceId, l.Time, l.Pid, l.Tid, l.Ino, l.Dev, l.Size, l.Image)
}

func (l LangExeEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*LangExeEvent)
	if !ok {
		return false
	}
	return l.EventType == otherConcrete.EventType && l.TraceId == otherConcrete.TraceId && l.Time == otherConcrete.Time && l.Pid == otherConcrete.Pid && l.Tid == otherConcrete.Tid && l.Ino == otherConcrete.Ino && l.Dev == otherConcrete.Dev && l.Size == otherConcrete.Size && l.Image == otherConcrete.Image
}

func (l *LangExeEvent) GetEventType() EventType {
	return l.EventType
}

func (l *LangExeEvent) GetTraceId() TraceId {
	return l.TraceId
}

func (l *LangExeEvent) GetPid() uint32 {
	return l.Pid
}

func (l *LangExeEvent) GetTid() uint32 {
	return l.Tid
}

func (l *LangExeEvent) GetTime() uint64 {
	return l.Time
}

var poolOfLangExeEvents = sync.Pool{
	New: func() any { return &LangExeEvent{} },
}

func NewLangExeEvent(raw []byte) *LangExeEvent {
	if len(raw) < 56 {
		return nil
	}
	l := poolOfLangExeEvents.Get().(*LangExeEvent)
	l.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	l.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	l.Time = binary.LittleEndian.Uint64(raw[8:])
	l.Pid = binary.LittleEndian.Uint32(raw[16:])
	l.Tid = binary.LittleEndian.Uint32(raw[20:])
	l.Ino = binary.LittleEndian.Uint64(raw[24:])
	l.Dev = binary.LittleEndian.Uint64(raw[32:])
	l.Size = binary.LittleEndian.Uint64(raw[40:])
	l.Image = binary.LittleEndian.Uint64(raw[48:])
	return l
}

func (l *LangExeEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, l)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (l *LangExeEvent) Recycle() {
	poolOfLangExeEvents.Put(l)
}

type JavaMarkEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Pid       uint32
	Tid       uint32
	Cookie    uint64
	Entry     uint64
}

func (j JavaMarkEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Tid:%v Cookie:%v Entry:%v", j.EventType, j.TraceId, j.Time, j.Pid, j.Tid, j.Cookie, j.Entry)
}

func (j JavaMarkEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*JavaMarkEvent)
	if !ok {
		return false
	}
	return j.EventType == otherConcrete.EventType && j.TraceId == otherConcrete.TraceId && j.Time == otherConcrete.Time && j.Pid == otherConcrete.Pid && j.Tid == otherConcrete.Tid && j.Cookie == otherConcrete.Cookie && j.Entry == otherConcrete.Entry
}

func (j *JavaMarkEvent) GetEventType() EventType {
	return j.EventType
}

func (j *JavaMarkEvent) GetTraceId() TraceId {
	return j.TraceId
}

func (j *JavaMarkEvent) GetPid() uint32 {
	return j.Pid
}

func (j *JavaMarkEvent) GetTid() uint32 {
	return j.Tid
}

func (j *JavaMarkEvent) GetTime() uint64 {
	return j.Time
}

var poolOfJavaMarkEvents = sync.Pool{
	New: func() any { return &JavaMarkEvent{} },
}

func NewJavaMarkEvent(raw []byte) *JavaMarkEvent {
	if len(raw) < 40 {
		return nil
	}
	j := poolOfJavaMarkEvents.Get().(*JavaMarkEvent)
	j.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	j.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	j.Time = binary.LittleEndian.Uint64(raw[8:])
	j.Pid = binary.LittleEndian.Uint32(raw[16:])
	j.Tid = binary.LittleEndian.Uint32(raw[20:])
	j.Cookie = binary.LittleEndian.Uint64(raw[24:])
	j.Entry = binary.LittleEndian.Uint64(raw[32:])
	return j
}

func (j *JavaMarkEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, j)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (j *JavaMarkEvent) Recycle() {
	poolOfJavaMarkEvents.Put(j)
}

type TcpSeqEvent struct {
	EventType EventType
	TraceId   TraceId
	Time      uint64
	Ret       int64
	Pid       uint32
	Tid       uint32
	Sk        uint64
	Seq       uint32
	Reserved  uint32
}

func (t TcpSeqEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Ret:%v Pid:%v Tid:%v Sk:%v Seq:%v Reserved:%v", t.EventType, t.TraceId, t.Time, t.Ret, t.Pid, t.Tid, t.Sk, t.Seq, t.Reserved)
}

func (t TcpSeqEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*TcpSeqEvent)
	if !ok {
		return false
	}
	return t.EventType == otherConcrete.EventType && t.TraceId == otherConcrete.TraceId && t.Time == otherConcrete.Time && t.Ret == otherConcrete.Ret && t.Pid == otherConcrete.Pid && t.Tid == otherConcrete.Tid && t.Sk == otherConcrete.Sk && t.Seq == otherConcrete.Seq && t.Reserved == otherConcrete.Reserved
}

func (t *TcpSeqEvent) GetEventType() EventType {
	return t.EventType
}

func (t *TcpSeqEvent) GetTraceId() TraceId {
	return t.TraceId
}

func (t *TcpSeqEvent) GetPid() uint32 {
	return t.Pid
}

func (t *TcpSeqEvent) GetTid() uint32 {
	return t.Tid
}

func (t *TcpSeqEvent) GetTime() uint64 {
	return t.Time
}

// GetRet returns the syscall return value carried by this event.
func (t *TcpSeqEvent) GetRet() int64 {
	return t.Ret
}

var poolOfTcpSeqEvents = sync.Pool{
	New: func() any { return &TcpSeqEvent{} },
}

func NewTcpSeqEvent(raw []byte) *TcpSeqEvent {
	if len(raw) < 48 {
		return nil
	}
	t := poolOfTcpSeqEvents.Get().(*TcpSeqEvent)
	t.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	t.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	t.Time = binary.LittleEndian.Uint64(raw[8:])
	t.Ret = int64(binary.LittleEndian.Uint64(raw[16:]))
	t.Pid = binary.LittleEndian.Uint32(raw[24:])
	t.Tid = binary.LittleEndian.Uint32(raw[28:])
	t.Sk = binary.LittleEndian.Uint64(raw[32:])
	t.Seq = binary.LittleEndian.Uint32(raw[40:])
	t.Reserved = binary.LittleEndian.Uint32(raw[44:])
	return t
}

func (t *TcpSeqEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, t)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (t *TcpSeqEvent) Recycle() {
	poolOfTcpSeqEvents.Put(t)
}

type MmsgEvent struct {
	EventType  EventType
	TraceId    TraceId
	Time       uint64
	Ret        int64
	Pid        uint32
	Tid        uint32
	TotalBytes uint64
	Sk         uint64
	Seq        uint32
	Flags      uint32
}

func (m MmsgEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Ret:%v Pid:%v Tid:%v TotalBytes:%v Sk:%v Seq:%v Flags:%v", m.EventType, m.TraceId, m.Time, m.Ret, m.Pid, m.Tid, m.TotalBytes, m.Sk, m.Seq, m.Flags)
}

func (m MmsgEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*MmsgEvent)
	if !ok {
		return false
	}
	return m.EventType == otherConcrete.EventType && m.TraceId == otherConcrete.TraceId && m.Time == otherConcrete.Time && m.Ret == otherConcrete.Ret && m.Pid == otherConcrete.Pid && m.Tid == otherConcrete.Tid && m.TotalBytes == otherConcrete.TotalBytes && m.Sk == otherConcrete.Sk && m.Seq == otherConcrete.Seq && m.Flags == otherConcrete.Flags
}

func (m *MmsgEvent) GetEventType() EventType {
	return m.EventType
}

func (m *MmsgEvent) GetTraceId() TraceId {
	return m.TraceId
}

func (m *MmsgEvent) GetPid() uint32 {
	return m.Pid
}

func (m *MmsgEvent) GetTid() uint32 {
	return m.Tid
}

func (m *MmsgEvent) GetTime() uint64 {
	return m.Time
}

// GetRet returns the syscall return value carried by this event.
func (m *MmsgEvent) GetRet() int64 {
	return m.Ret
}

var poolOfMmsgEvents = sync.Pool{
	New: func() any { return &MmsgEvent{} },
}

func NewMmsgEvent(raw []byte) *MmsgEvent {
	if len(raw) < 56 {
		return nil
	}
	m := poolOfMmsgEvents.Get().(*MmsgEvent)
	m.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	m.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	m.Time = binary.LittleEndian.Uint64(raw[8:])
	m.Ret = int64(binary.LittleEndian.Uint64(raw[16:]))
	m.Pid = binary.LittleEndian.Uint32(raw[24:])
	m.Tid = binary.LittleEndian.Uint32(raw[28:])
	m.TotalBytes = binary.LittleEndian.Uint64(raw[32:])
	m.Sk = binary.LittleEndian.Uint64(raw[40:])
	m.Seq = binary.LittleEndian.Uint32(raw[48:])
	m.Flags = binary.LittleEndian.Uint32(raw[52:])
	return m
}

func (m *MmsgEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, m)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (m *MmsgEvent) Recycle() {
	poolOfMmsgEvents.Put(m)
}

type ActivationEvent struct {
	EventType    EventType
	TraceId      TraceId
	Time         uint64
	Pid          uint32
	Class        uint32
	Start        uint64
	Bound        uint64
	CreatorPid   uint32
	Reserved     uint32
	CreatorStart uint64
}

func (a ActivationEvent) String() string {
	return fmt.Sprintf("EventType:%v TraceId:%v Time:%v Pid:%v Class:%v Start:%v Bound:%v CreatorPid:%v Reserved:%v CreatorStart:%v", a.EventType, a.TraceId, a.Time, a.Pid, a.Class, a.Start, a.Bound, a.CreatorPid, a.Reserved, a.CreatorStart)
}

func (a ActivationEvent) Equals(other any) bool {
	otherConcrete, ok := other.(*ActivationEvent)
	if !ok {
		return false
	}
	return a.EventType == otherConcrete.EventType && a.TraceId == otherConcrete.TraceId && a.Time == otherConcrete.Time && a.Pid == otherConcrete.Pid && a.Class == otherConcrete.Class && a.Start == otherConcrete.Start && a.Bound == otherConcrete.Bound && a.CreatorPid == otherConcrete.CreatorPid && a.Reserved == otherConcrete.Reserved && a.CreatorStart == otherConcrete.CreatorStart
}

func (a *ActivationEvent) GetEventType() EventType {
	return a.EventType
}

func (a *ActivationEvent) GetTraceId() TraceId {
	return a.TraceId
}

func (a *ActivationEvent) GetPid() uint32 {
	return a.Pid
}

func (a *ActivationEvent) GetTime() uint64 {
	return a.Time
}

var poolOfActivationEvents = sync.Pool{
	New: func() any { return &ActivationEvent{} },
}

func NewActivationEvent(raw []byte) *ActivationEvent {
	if len(raw) < 56 {
		return nil
	}
	a := poolOfActivationEvents.Get().(*ActivationEvent)
	a.EventType = EventType(binary.LittleEndian.Uint32(raw[0:]))
	a.TraceId = TraceId(binary.LittleEndian.Uint32(raw[4:]))
	a.Time = binary.LittleEndian.Uint64(raw[8:])
	a.Pid = binary.LittleEndian.Uint32(raw[16:])
	a.Class = binary.LittleEndian.Uint32(raw[20:])
	a.Start = binary.LittleEndian.Uint64(raw[24:])
	a.Bound = binary.LittleEndian.Uint64(raw[32:])
	a.CreatorPid = binary.LittleEndian.Uint32(raw[40:])
	a.Reserved = binary.LittleEndian.Uint32(raw[44:])
	a.CreatorStart = binary.LittleEndian.Uint64(raw[48:])
	return a
}

func (a *ActivationEvent) Bytes() ([]byte, error) {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, a)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *ActivationEvent) Recycle() {
	poolOfActivationEvents.Put(a)
}
