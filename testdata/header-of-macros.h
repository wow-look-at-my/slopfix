#pragma once
#include <linux/version.h>
#include <signal.h>
#define SEC(Name) __attribute__((section(Name)))
#if LINUX_VERSION_CODE >= KERNEL_VERSION(2,6,27)
#define X 1
#else
#define X 2
#endif
