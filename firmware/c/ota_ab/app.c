// Try-Before-You-Buy A/B OTA application (slot B, version 2).
//
// The image is built with PICO_CRT0_IMAGE_TYPE_TBYB=1, so the bootrom enters
// it under a 16.7 s watchdog after a FLASH_UPDATE boot. It must self-test and
// call rom_explicit_buy() to clear the TBYB bit and erase slot A's block loop;
// otherwise a watchdog reset makes the next normal boot pick the old slot A.
#include <stdint.h>
#include <stdio.h>

#include "boot/picoboot_constants.h"
#include "hardware/watchdog.h"
#include "pico/bootrom.h"
#include "pico/stdlib.h"

#ifndef APP_SELFTEST_FAIL
#define APP_SELFTEST_FAIL 0
#endif

static uint8_t workarea[4096] __attribute__((aligned(4)));

static const char *boot_type_name(uint8_t type) {
    switch (type & 0x7f) {
    case BOOT_TYPE_NORMAL:
        return "normal";
    case BOOT_TYPE_BOOTSEL:
        return "bootsel";
    case BOOT_TYPE_RAM_IMAGE:
        return "ram-image";
    case BOOT_TYPE_FLASH_UPDATE:
        return "flash-update";
    default:
        return "other";
    }
}

int main(void) {
    stdio_init_all();
    boot_info_t bi = {0};
    rom_get_boot_info(&bi);
    bool pending = (bi.tbyb_and_update_info & BOOT_TBYB_AND_UPDATE_FLAG_BUY_PENDING) != 0;
    printf("slot B v2: boot partition %d, boot-type %s, tbyb-pending %u\n",
           bi.partition, boot_type_name(bi.boot_type), pending ? 1u : 0u);

    if (pending && APP_SELFTEST_FAIL) {
        printf("slot B v2: self-test FAILED, not buying; watchdog will reset\n");
        // Shorten the bootrom's TBYB watchdog so the rollback is quick.
        watchdog_enable(300, false);
        while (true) {
            sleep_ms(100);
        }
    }
    if (pending) {
        printf("slot B v2: self-test ok, calling explicit_buy\n");
        int rc = rom_explicit_buy(workarea, sizeof(workarea));
        rom_get_boot_info(&bi);
        bool still_pending = (bi.tbyb_and_update_info & BOOT_TBYB_AND_UPDATE_FLAG_BUY_PENDING) != 0;
        printf("slot B v2: explicit_buy returned %d, tbyb-pending now %u\n",
               rc, still_pending ? 1u : 0u);
        printf("slot B v2: rebooting normally to verify persistence\n");
        rom_reboot(REBOOT2_FLAG_REBOOT_TYPE_NORMAL, 50, 0, 0);
        while (true) {
            tight_loop_contents();
        }
    }
    printf("slot B v2: bought image is now the persistent boot slot\n");
    while (true) {
        sleep_ms(500);
    }
}
