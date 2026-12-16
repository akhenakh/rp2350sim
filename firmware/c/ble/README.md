# ble_temp_reader

Stock Pico W BTstack BLE fixtures used by the virtual CYW43 BLE controller.

- `client.c` is `bluetooth/ble_temp_sensor/client.c` (GATT central client).
- `server/server.c` + `temp_sensor.gatt` are
  `bluetooth/ble_temp_sensor/server.c` (GATT peripheral server).
- `secure/client.c` and `secure/server.c` + `temp_sensor.gatt` are
  `bluetooth/ble_secure_temp_sensor/*` (LE Secure Connections Just Works,
  security setting 0).
- `btstack_config.h` and `btstack_config_common.h` are the shared example
  configs.

The sources are copied unmodified from pico-examples SDK 2.3.1, commit
`0d62f75b`, under their BSD-3-Clause licence. `CMakeLists.txt` enables UART
stdio so the emulator console captures the output, and builds
`ble_temp_reader`, `ble_temp_server`, `ble_secure_temp_client` and
`ble_secure_temp_server`.

```sh
task firmware:ble
task run:ble
```
