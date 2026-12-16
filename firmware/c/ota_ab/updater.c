// A/B OTA updater (slot A, version 1). It writes an embedded TBYB v2 image to
// slot B using the partition table discovered through the bootrom, then asks
// for a FLASH_UPDATE reboot with the updated partition's storage base. If the
// new image was never bought, the next boot returns here and the bytes in slot
// B make the updater refuse to reinstall it, completing the rollback path.
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#include "boot/picobin.h"
#include "boot/picoboot_constants.h"
#include "hardware/flash.h"
#include "hardware/regs/addressmap.h"
#include "pico/bootrom.h"
#include "pico/stdlib.h"

extern const uint8_t ota_payload_bin[];
extern const uint32_t ota_payload_bin_len;

typedef void (*rom_void_fn)(void);
typedef void (*rom_erase_fn)(uint32_t, size_t, uint32_t, uint8_t);
typedef void (*rom_program_fn)(uint32_t, const uint8_t *, size_t);
typedef int (*rom_reboot_fn)(uint32_t, uint32_t, uint32_t, uint32_t);

static rom_void_fn g_connect;
static rom_void_fn g_exit_xip;
static rom_erase_fn g_erase;
static rom_program_fn g_program;
static rom_void_fn g_flush;
static rom_void_fn g_enter_xip;
static rom_reboot_fn g_reboot;

static uint8_t staging[64 * 1024] __attribute__((aligned(4)));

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

// Execute from SRAM while QMI is in serial mode during erase/program.
static void __no_inline_not_in_flash_func(run_update)(uint32_t offset, uint32_t len) {
    uint32_t program_len = (len + FLASH_PAGE_SIZE - 1) & ~(FLASH_PAGE_SIZE - 1);
    uint32_t erase_len = (len + FLASH_SECTOR_SIZE - 1) & ~(FLASH_SECTOR_SIZE - 1);
    g_connect();
    g_exit_xip();
    g_erase(offset, erase_len, FLASH_SECTOR_SIZE, 0x20);
    g_program(offset, staging, program_len);
    g_flush();
    g_enter_xip();
    g_reboot(REBOOT2_FLAG_REBOOT_TYPE_FLASH_UPDATE, 50, offset, 0);
    while (true) {
        tight_loop_contents();
    }
}

int main(void) {
    stdio_init_all();
    boot_info_t bi = {0};
    rom_get_boot_info(&bi);
    printf("slot A v1: boot partition %d, boot-type %s, tbyb-pending %u\n",
           bi.partition, boot_type_name(bi.boot_type),
           (bi.tbyb_and_update_info & BOOT_TBYB_AND_UPDATE_FLAG_BUY_PENDING) ? 1u : 0u);

    int bpart = rom_get_b_partition(0);
    uint32_t pinfo[3] = {0};
    int rc = -1;
    if (bpart >= 0) {
        rc = rom_get_partition_table_info(
            pinfo, 3,
            PT_INFO_PARTITION_LOCATION_AND_FLAGS | PT_INFO_SINGLE_PARTITION |
                ((uint32_t)bpart << 24));
    }
    if (bpart < 0 || rc < 3) {
        printf("slot A v1: no usable A/B partition table (b=%d rc=%d)\n", bpart, rc);
        while (true) {
            sleep_ms(500);
        }
    }
    uint32_t b_off =
        ((pinfo[1] & PICOBIN_PARTITION_LOCATION_FIRST_SECTOR_BITS) >>
         PICOBIN_PARTITION_LOCATION_FIRST_SECTOR_LSB) *
        4096u;
    uint32_t b_first_word = *(volatile uint32_t *)(XIP_NOCACHE_NOALLOC_NOTRANSLATE_BASE + b_off);
    if (b_first_word != 0xffffffffu) {
        printf("slot A v1: slot B still holds unbought TBYB image at %#x; rollback complete\n",
               b_off);
        while (true) {
            sleep_ms(500);
        }
    }

    if (ota_payload_bin_len > sizeof(staging)) {
        printf("slot A v1: payload too large\n");
        while (true) {
            sleep_ms(500);
        }
    }
    g_connect = (rom_void_fn)rom_func_lookup_inline(ROM_FUNC_CONNECT_INTERNAL_FLASH);
    g_exit_xip = (rom_void_fn)rom_func_lookup_inline(ROM_FUNC_FLASH_EXIT_XIP);
    g_erase = (rom_erase_fn)rom_func_lookup_inline(ROM_FUNC_FLASH_RANGE_ERASE);
    g_program = (rom_program_fn)rom_func_lookup_inline(ROM_FUNC_FLASH_RANGE_PROGRAM);
    g_flush = (rom_void_fn)rom_func_lookup_inline(ROM_FUNC_FLASH_FLUSH_CACHE);
    g_enter_xip = (rom_void_fn)rom_func_lookup_inline(ROM_FUNC_FLASH_ENTER_CMD_XIP);
    g_reboot = (rom_reboot_fn)rom_func_lookup_inline(ROM_FUNC_REBOOT);
    if (!g_connect || !g_exit_xip || !g_erase || !g_program || !g_flush || !g_enter_xip || !g_reboot) {
        printf("slot A v1: missing ROM flash service\n");
        while (true) {
            sleep_ms(500);
        }
    }
    memset(staging, 0xFF, sizeof(staging));
    memcpy(staging, ota_payload_bin, ota_payload_bin_len);
    printf("slot A v1: writing %u-byte TBYB image to slot B at %#x\n",
           (unsigned)ota_payload_bin_len, b_off);
    printf("slot A v1: rom_reboot FLASH_UPDATE -> slot B\n");
    run_update(b_off, ota_payload_bin_len);
}
