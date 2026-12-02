#include <TargetConditionals.h>
#include <cstdio>

int main() {
#if TARGET_OS_OSX
  std::puts("hello from macOS, built on a Namespace Mac worker");
#endif
  return 0;
}
