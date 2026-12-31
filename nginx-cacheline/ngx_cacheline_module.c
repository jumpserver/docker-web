#include <ngx_config.h>
#include <ngx_core.h>

/*
 * On some Hygon VMs glibc reports a one-byte L1 cache line.  Nginx uses
 * this as the SSI hash bucket size even when SSI is disabled (nginx#1555).
 * A core module's create_conf runs at load_module, before stream/http.
 */
static void *
ngx_cacheline_create_conf(ngx_cycle_t *cycle)
{
    if (ngx_cacheline_size == 1) {
        ngx_cacheline_size = NGX_CPU_CACHE_LINE;
        ngx_log_error(NGX_LOG_WARN, cycle->log, 0,
                      "invalid CPU cache line size 1, using %ui",
                      ngx_cacheline_size);
    }

    return &ngx_cacheline_size;
}

static ngx_core_module_t ngx_cacheline_ctx = {
    ngx_string("cacheline"),
    ngx_cacheline_create_conf,
    NULL
};

ngx_module_t ngx_cacheline_module = {
    NGX_MODULE_V1,
    &ngx_cacheline_ctx,
    NULL,
    NGX_CORE_MODULE,
    NULL, NULL, NULL, NULL, NULL, NULL, NULL,
    NGX_MODULE_V1_PADDING
};
