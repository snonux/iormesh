// The C++ program of TestCodeStacks; see save.c.
#include <cstdlib>
#include <fstream>
#include <iostream>
#include <string>
#include <unistd.h>

namespace shop {
template <class T> class Store {
  public:
    __attribute__((noinline)) bool save_order(const T &path) {
        std::ofstream out(path); // the open
        out << path;
        return out.good();
    }
};
} // namespace shop

static __attribute__((noinline)) bool handle(shop::Store<std::string> &store, const std::string &path) {
    bool ok = store.save_order(path); // the call
    return ok && !path.empty();
}

int main(int argc, char **argv) {
    const char *startup = std::getenv("IORMESH_WORKLOAD_STARTUP_FILE");
    shop::Store<std::string> store;

    std::cout << getpid() << std::endl;
    while (access(startup, F_OK))
        usleep(100000);
    for (int i = 0; i < 50; i++, usleep(100000))
        if (!handle(store, argv[argc - 1]))
            return 1;
    return 0;
}
