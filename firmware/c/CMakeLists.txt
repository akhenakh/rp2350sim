cmake_minimum_required(VERSION 3.13)

if (NOT DEFINED ENV{PICO_SDK_PATH})
    message(FATAL_ERROR "set PICO_SDK_PATH to the pico-sdk checkout")
endif()

include($ENV{PICO_SDK_PATH}/pico_sdk_init.cmake)

project(rp2350sim_c C CXX ASM)
set(CMAKE_C_STANDARD 11)

pico_sdk_init()

add_executable(hello hello/main.c)
target_link_libraries(hello pico_stdlib)

add_executable(usbhello usbhello/main.c)
target_link_libraries(usbhello pico_stdlib)

add_executable(usbecho usbecho/main.c)
target_link_libraries(usbecho pico_stdlib)

add_executable(aontimer aontimer/main.c)
target_link_libraries(aontimer pico_stdlib pico_aon_timer)

set(FATFS_SRC "$ENV{PICO_SDK_PATH}/lib/tinyusb/lib/fatfs/source")
add_executable(sdfat sdfat/main.c
    ${FATFS_SRC}/ff.c
    ${FATFS_SRC}/ffsystem.c
    ${FATFS_SRC}/ffunicode.c)
target_include_directories(sdfat PRIVATE ${FATFS_SRC})
target_link_libraries(sdfat pico_stdlib hardware_spi)

add_executable(itmdemo itmdemo/main.c)
target_link_libraries(itmdemo pico_stdlib)

add_executable(rtosctx rtosctx/main.c)
target_link_libraries(rtosctx pico_stdlib)

add_executable(inputs inputs/main.c)
target_link_libraries(inputs pico_stdlib hardware_adc)

add_executable(blinky blinky/main.c)
target_link_libraries(blinky pico_stdlib)

add_executable(floatdemo floatdemo/main.c)
target_link_libraries(floatdemo pico_stdlib)

add_executable(dcp dcp/main.c)
target_link_libraries(dcp pico_stdlib)

add_executable(multicore multicore/main.c)
target_link_libraries(multicore pico_stdlib pico_multicore)

add_executable(otp otp/main.c)
target_link_libraries(otp pico_stdlib)

add_executable(debug debug/main.c)
target_link_libraries(debug pico_stdlib)

add_executable(hang hang/main.c)
target_link_libraries(hang pico_stdlib)

add_executable(psram psram/main.c)
target_link_libraries(psram pico_stdlib hardware_psram)
pico_override_psram_size(psram 8388608)
target_compile_definitions(psram PRIVATE PICO_PSRAM_CS_PIN=8)

add_executable(lcd4 lcd4/main.c)
target_link_libraries(lcd4 pico_stdlib hardware_pio hardware_dma hardware_i2c hardware_pwm hardware_clocks)
pico_generate_pio_header(lcd4 ${CMAKE_CURRENT_SOURCE_DIR}/lcd4/rgb.pio)

add_executable(ota2 ota2/main.c)
target_link_libraries(ota2 pico_stdlib)

set(OTA2_BIN ${CMAKE_CURRENT_BINARY_DIR}/ota2.bin)
set(OTA2_IMAGE_C ${CMAKE_CURRENT_BINARY_DIR}/ota2_image.c)
add_custom_command(
    OUTPUT ${OTA2_IMAGE_C}
    COMMAND python3 ${CMAKE_CURRENT_SOURCE_DIR}/bin2c.py ${OTA2_BIN} ${OTA2_IMAGE_C} ota2_bin
    DEPENDS ota2 ${OTA2_BIN}
    COMMENT "Embedding ota2.bin in the OTA updater"
    VERBATIM)
set_source_files_properties(${OTA2_IMAGE_C} PROPERTIES GENERATED TRUE)

add_executable(ota ota/main.c ${OTA2_IMAGE_C})
target_link_libraries(ota pico_stdlib hardware_flash)
add_dependencies(ota ota2)

# A/B OTA with Try-Before-You-Buy: slot A updater embeds a slot B image marked
# PICO_CRT0_IMAGE_TYPE_TBYB=1. Two payloads exercise explicit_buy and rollback.
add_executable(ota_b_good ota_ab/app.c)
target_compile_definitions(ota_b_good PRIVATE
    PICO_CRT0_IMAGE_TYPE_TBYB=1 PICO_CRT0_VERSION_MAJOR=2 PICO_CRT0_VERSION_MINOR=0
    APP_SELFTEST_FAIL=0)
target_link_libraries(ota_b_good pico_stdlib hardware_flash hardware_watchdog)
pico_enable_stdio_uart(ota_b_good 1)
pico_enable_stdio_usb(ota_b_good 0)
pico_add_extra_outputs(ota_b_good)

add_executable(ota_b_bad ota_ab/app.c)
target_compile_definitions(ota_b_bad PRIVATE
    PICO_CRT0_IMAGE_TYPE_TBYB=1 PICO_CRT0_VERSION_MAJOR=2 PICO_CRT0_VERSION_MINOR=0
    APP_SELFTEST_FAIL=1)
target_link_libraries(ota_b_bad pico_stdlib hardware_flash hardware_watchdog)
pico_enable_stdio_uart(ota_b_bad 1)
pico_enable_stdio_usb(ota_b_bad 0)
pico_add_extra_outputs(ota_b_bad)

foreach(payload good bad)
    set(OTA_B_BIN_${payload} ${CMAKE_CURRENT_BINARY_DIR}/ota_b_${payload}.bin)
    set(OTA_B_IMAGE_C_${payload} ${CMAKE_CURRENT_BINARY_DIR}/ota_b_${payload}_image.c)
    add_custom_command(
        OUTPUT ${OTA_B_IMAGE_C_${payload}}
        COMMAND python3 ${CMAKE_CURRENT_SOURCE_DIR}/bin2c.py
            ${OTA_B_BIN_${payload}} ${OTA_B_IMAGE_C_${payload}} ota_payload_bin
        DEPENDS ota_b_${payload} ${OTA_B_BIN_${payload}}
        COMMENT "Embedding ota_b_${payload}.bin in the A/B updater"
        VERBATIM)
    set_source_files_properties(${OTA_B_IMAGE_C_${payload}} PROPERTIES GENERATED TRUE)

    add_executable(ota_ab_${payload} ota_ab/updater.c ${OTA_B_IMAGE_C_${payload}})
    target_compile_definitions(ota_ab_${payload} PRIVATE
        PICO_CRT0_VERSION_MAJOR=1 PICO_CRT0_VERSION_MINOR=0)
    target_link_libraries(ota_ab_${payload} pico_stdlib hardware_flash)
    pico_enable_stdio_uart(ota_ab_${payload} 1)
    pico_enable_stdio_usb(ota_ab_${payload} 0)
    pico_add_extra_outputs(ota_ab_${payload})
    add_dependencies(ota_ab_${payload} ota_b_${payload})

    set(OTA_AB_BIN_${payload} ${CMAKE_CURRENT_BINARY_DIR}/ota_ab_${payload}.bin)
    set(OTA_AB_FLASH_${payload} ${CMAKE_CURRENT_BINARY_DIR}/ota_ab_${payload}_flash.bin)
    add_custom_command(
        OUTPUT ${OTA_AB_FLASH_${payload}}
        COMMAND python3 ${CMAKE_CURRENT_SOURCE_DIR}/ota_ab/mkflash.py
            ${OTA_AB_BIN_${payload}} ${OTA_AB_FLASH_${payload}}
        DEPENDS ota_ab_${payload} ${OTA_AB_BIN_${payload}}
            ${CMAKE_CURRENT_SOURCE_DIR}/ota_ab/mkflash.py
        COMMENT "Building A/B OTA flash image (${payload})"
        VERBATIM)
    add_custom_target(ota_ab_${payload}_flash ALL DEPENDS ${OTA_AB_FLASH_${payload}})
endforeach()

foreach(app hello blinky floatdemo dcp multicore otp psram debug hang ota ota2 rtosctx inputs itmdemo sdfat)
    pico_enable_stdio_uart(${app} 1)
    pico_enable_stdio_usb(${app} 0)
    pico_add_extra_outputs(${app})
endforeach()

# TinyUSB CDC stdio: exercises a descriptor-driven USB host (pico_enable_stdio_usb).
pico_enable_stdio_uart(usbhello 0)
pico_enable_stdio_usb(usbhello 1)
pico_add_extra_outputs(usbhello)

pico_enable_stdio_uart(usbecho 0)
pico_enable_stdio_usb(usbecho 1)
pico_add_extra_outputs(usbecho)

pico_enable_stdio_uart(aontimer 1)
pico_enable_stdio_usb(aontimer 0)
pico_add_extra_outputs(aontimer)

# Touch-LCD-4 demo: USB CDC console like the Waveshare demos.
pico_enable_stdio_uart(lcd4 0)
pico_enable_stdio_usb(lcd4 1)
pico_add_extra_outputs(lcd4)
