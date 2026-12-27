# LinHT Web

The web interface of the LinHT radio, for computers and phones. Connect the radio by USB and open `http://10.17.17.17`.

## What it does

| App | |
|---|---|
| **Radio** | Shows the SX1255 transceiver. After "Take over radio" it can be changed: mode, frequencies, gains, attenuators, registers |
| **Settings** | Edits `settings.yaml`, without touching its comments or what the radio has changed meanwhile |
| **Services** | Starts, stops and restarts the `linht-*` services and shows their logs |
| **Terminal** | Root shells |
| **Files** | Upload, download, rename and delete |
| **Update** | Installs a new system into the slot that is not running |
| **System** | State of the radio, its clock and the theme of the page |

There is no login: everybody who can reach the radio over the network can use it. Other web sites cannot.

## How it works

One Go program serves the page and a small HTTP API. It works directly with systemd, the settings file, the radio chip and `linht-update`. The page is plain JavaScript without a build step, and is built into the program.

The radio chip belongs to `linht-menu`. A page that takes it over stops the menu. When the page releases the radio, is closed or loses the connection, the transmitter is switched off and the menu starts again.

## Building

```sh
make dev      # try it on a computer, with a simulated radio
make arm64    # build it for the radio, with Go 1.22 or newer
make deploy   # put it on the radio
make test     # tests of the server
make check    # tests of the page
```

`linht-web -help` lists the options.

## License

GNU AGPL 3.0, see [LICENSE](LICENSE). The page includes [xterm.js](web/vendor/LICENSES.txt) (MIT) and a [font](web/img/LinHTField6x12-OFL.txt) made from Terminus (OFL).
