namespace lib {
#include "api.h"
}
int x() { lib::z_t z = {4}; return lib::api_run(&z); }
