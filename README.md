# LinHT Web

The web interface of the LinHT radio, for computers and phones. Connect the radio by USB and open `http://10.17.17.17`.

## What it does

| App | |
|---|---|
| **Channels** | The memory channels of the radio, up to 5000, in all its modes: FM, AM, SSB, M17, TETRA DMO and TMO, RADE2, RS41, FT8/FT4/WSPR, APRS, DMR, YSF, D-STAR, NXDN and dPMR, with the settings of each (tones, power, noise reduction, FARGAN and others). Imports and exports CSV files, also those of CHIRP |
| **Contacts** | Your own contacts, and the list of [RadioID](https://radioid.net) after you have downloaded it there. What you enter yourself goes before it |
| **Log** | What the radio heard and sent (the LOG of the menu), newest first, with a filter. Deletes entries and exports them as CSV (all of them) or ADIF (the amateur contacts among them) |
| **Settings** | Edits `settings.yaml`, without touching its comments or what the radio has changed meanwhile |
| **Services** | Starts, stops and restarts the `linht-*` services and shows their logs |
| **SX1255** | Shows the transceiver chip. After "Take over radio" it can be changed: mode, frequencies, gains, attenuators, registers |
| **Terminal** | Root shells |
| **Files** | Upload, download, rename and delete |
| **Update** | Installs a new system into the slot that is not running |
| **System** | State of the radio, its clock and the theme of the page |

## Password

Over the USB cable the page needs no login: the cable goes to your own computer. Over all other networks, such as FART, it asks for the password of the radio. The radio makes one at its first start, for example `hxq7-m2ka-wt9e`, and shows it in the menu: SYSTEM, then ENT. The **System** app shows it and changes it, over USB only. Other web sites cannot use the radio either way.

The password is never sent. The page gets a random challenge from the radio and answers with a proof made of the password (PBKDF2-HMAC-SHA256, 50000 rounds, then HMAC of the challenge). Both then make a session key from it, which is never sent either, and the page signs each request with it. Each answer of the radio is signed too, and so is every message of the terminal and the SX1255 app, and the SHA-256 of each upload. Somebody who listens to a radio link hears everything the page shows, but cannot log in, cannot send a heard request again, and cannot make or change a request, an answer, a message or an upload: what was changed is refused, and a station that also transmits can only stop the traffic. Amateur radio links may not be encrypted, but they may be signed. One gap stays: the files of the page itself (login.html and its scripts) come over the same link unsigned, because a browser runs them before anything can be checked. A station that transmits could send a changed login page that takes the password. Only HTTPS would close that, which is encryption. A session ends after 12 hours without use, at a logout, or when linht-web restarts.

The password is in `/var/lib/linht/web-password` (root only) and stays across updates. `-open-on` names the interface without a login (`usb0`), `-password-file` the file. Over USB the radio also needs no password for `ssh root@10.17.17.17`, over other networks only keys in `/root/.ssh/authorized_keys` let anyone in (meta-linht-software, `linht-usb-only`).

## How it works

One Go program serves the page and a small HTTP API. It works directly with systemd, the settings file, the radio chip and `linht-update`. The page is plain JavaScript without a build step, and is built into the program.

Channels and contacts are SQLite databases in `/var/lib/linht`, written with the `sqlite3` program. `linht-menu` reads them: its MEM mode uses the channels, DMR shows a caller with the name from the contacts or RadioID. The log is `/home/log/log.db`, which `linht-menu` writes.

The radio chip belongs to `linht-menu`. A page that takes it over stops the menu. When the page releases the radio, is closed or loses the connection, the transmitter is switched off and the menu starts again.

## Building

```sh
make dev      # try it on a computer, with a simulated radio
make arm64    # build it for the radio, with Go 1.22 or newer
make deploy   # put it on the radio
make test     # tests of the server
make check    # tests of the page
```

The tests need `sqlite3`. `linht-web -help` lists the options.

## License

GNU AGPL 3.0, see [LICENSE](LICENSE). The page includes [xterm.js](web/vendor/LICENSES.txt) (MIT) and a [font](web/img/LinHTField6x12-OFL.txt) made from Terminus (OFL).
