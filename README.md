# valdog

A very small Windows tray app that tells the [valdog](https://valdog.kryo.dev) web app when you are in a
VALORANT match and fetches the match roster from your local Riot Client. No injection, no memory reading, no input
automation, no writing to game files.

![valdog lobby](docs/valdog.png)

## Getting started

1. Download the latest [`valdog.exe`](https://github.com/kryo1337/valdog/releases/latest) - a
   single binary, no installer, and run it. It lives in the tray.
2. Click **log in** in the tray menu - it opens the browser, where you sign in with Discord and
   approve the pairing code.
3. **OPTIONAL** To get the complete data about the players in your lobby, generate your own
   [third-party Riot API key](https://api.henrikdev.xyz/dashboard/api-keys) and paste it in the
   web app under **settings**.

Everything else happens in the tray menu: the current status, **open web app**,
**start / stop tracking**, **autostart** at login, an **update available** entry when there is a
newer release, the version it was built from, and **quit**.

## Disclaimer

valdog is an educational project, built purely for educational purposes. It is not meant to give
anyone an unfair advantage and its use for cheating or any kind of foul play is not encouraged,
everyone uses it at their own risk. It isn't endorsed by Riot Games and doesn't reflect the views
or opinions of Riot Games or anyone officially involved in producing or managing Riot Games
properties. Riot Games and all associated properties are trademarks or registered trademarks of
Riot Games, Inc.
