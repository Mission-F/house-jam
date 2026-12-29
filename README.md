<p align="center"><img src="docs/icon.png" width="96" alt="House Jam icon"></p>

<h1 align="center">House Jam</h1>

**A shared Spotify queue for your Sonos. Guests scan a QR code and pick the next song: no app, no account.**
You stay in charge from your phone. It runs at home on a NAS or any Docker host, and uses about **15 MB of RAM**.

*[Leggi in italiano](README.it.md)*

![House Jam: the player for the host, the player for a guest, the settings](docs/overview.jpg)

**[Install](#install)** · **[Connect your Spotify](#connect-your-spotify)** · **[Invite your guests](#invite-your-guests)** · **[Problems](#something-is-not-working)**

## What it does

**Guests** open a web page and, if they like, type their name. They search for a song and choose *Play next* or *Add to the end*. Everyone sees who picked what.

**You**, with a PIN, also get:

- play, pause, skip, a slider to move inside the song, precise volume, and the choice of speaker;
- your playlists, your liked songs, albums, and Spotify's best-known playlists;
- control of the queue: remove a song, empty the queue, or clear the whole Jam;
- a switch that closes the Jam to guests when the evening is over;
- cards to print with the QR code, and a second code for your Wi-Fi if you want it;
- two looks and five colour sets, changed for everyone with one tap.

Requests always play before your playlist, and the playlist carries on afterwards. The app is in English, and in Italian on phones set to Italian. You can add it to the Home Screen.

### Made for phones, iPhone Duo included

House Jam is designed for mobile first: large buttons, one-handed use, no accidental zoom. It is also optimised for **iPhone Duo**. Closed, it keeps clear of the controls on the right. Open, the player stays on the left while you search or browse on the right. Tablets and computers get the same two-column layout.

![House Jam on an open iPhone Duo](docs/duo.jpg)

![The five colour sets](docs/colours.jpg)

## What you need

- One or more **Sonos** speakers.
- **Spotify Premium**, added as a service in the Sonos app. If Spotify already plays from the Sonos app, you are fine. If not, [add it now](#add-spotify-to-sonos).
- A computer that stays on, with **Docker**: a NAS, a mini PC, a Raspberry Pi. It must be on the same network as the speakers.

## Add Spotify to Sonos

Skip this if Spotify already plays from the Sonos app. Otherwise do it once, on your phone:

1. Open the **Sonos** app and tap the **Account** icon.
2. Tap **Content Services**, then **Add Content Service**.
3. Choose **Spotify** and tap **Add to Sonos**.
4. Follow the steps on the screen and log in with your Premium account.
5. Check it: play any Spotify song from the Sonos app. If you hear it, you are done.

In older versions of the Sonos app the path is **Settings → Services & Voice → Add a service**. If something does not match, see the [Sonos guide](https://support.sonos.com/en/article/add-a-content-service-to-sonos).

**Why is this needed?** House Jam does not stream music. It tells the speaker which song to play, and the speaker gets it straight from Spotify. That is why House Jam is so light, and why the speaker needs its own link to Spotify.

## Install

1. Copy [`compose.yaml`](compose.yaml) to that computer and change two lines:

   | Setting | What to write |
   |---|---|
   | `ADMIN_PIN` | A PIN of your choice. House Jam does not start until you change it. |
   | `SONOS_SUBNET` | Your home network. If the speaker's address is `192.168.1.23`, write `192.168.1.0/24`. If it is `192.168.0.23`, write `192.168.0.0/24`. The Sonos app shows the address under *About My System*. |

2. Start it:

   ```bash
   docker compose up -d
   ```

3. On your phone or computer open `http://ADDRESS-OF-THAT-COMPUTER:8899`, tap **Admin** and enter your PIN.

**On TrueNAS:** Apps → Discover Apps → ⋮ → Install via YAML, then paste the same file.

There is one optional setting, `PUBLIC_URL`: the address written in the QR code. Without it, the code uses the address you opened the page with.

## Connect your Spotify

House Jam searches for songs through your own Spotify account. Spotify asks you to create a small free "app" for this. It is only a form to fill in, **you do it once and it takes about five minutes**. A computer is easier than a phone, because you will copy and paste.

### Part 1: get your Client ID

1. Go to **[developer.spotify.com/dashboard](https://developer.spotify.com/dashboard)** and log in with your usual Spotify account, the Premium one. If it asks you to accept the terms, accept them.
2. Press **Create app** and fill in the form:

   | Field | What to write |
   |---|---|
   | App name | `House Jam` (any name works) |
   | App description | `Music at home` (any text works) |
   | Redirect URI | Copy this line exactly: `http://127.0.0.1:8899/callback` |

   If the form also asks which API you want to use, choose **Web API**.
3. Accept the terms and press **Save**.
4. The page of your new app opens. Copy the **Client ID**: it is a code of 32 letters and numbers. You do **not** need the Client Secret.

> [!IMPORTANT]
> Leave the Redirect URI exactly as it is written here. Do not put your NAS address in it, and do not change `127.0.0.1` to `localhost`: Spotify would refuse it.

### Part 2: connect it to House Jam

<img src="docs/spotify.jpg" width="300" align="right" alt="The Spotify section of House Jam">

1. In House Jam, as admin, open **More** and go down to **Spotify**.
2. Paste the code into **Client ID** and press **Sign in with Spotify**.
3. A Spotify page opens. Press **Agree**.
4. Now the browser says **the page cannot be opened**. *This is meant to happen: it worked.* What you need is in the address bar at the top.
5. Copy the **whole address** from the address bar. It starts with `http://127.0.0.1:8899/callback?code=`
6. Go back to House Jam, paste it into the last box and press **Done**.

It says *Spotify connected*. Open **Search**, look for a song, and you are ready.

<br clear="right">

### If something goes wrong here

| What you see | What to do |
|---|---|
| `INVALID_CLIENT: Invalid redirect URI` | The Redirect URI in your Spotify app is different. Open the app in the dashboard, edit it, paste `http://127.0.0.1:8899/callback` and save. |
| *address invalid or expired* | Press **Sign in with Spotify** again and copy the new address. Each one works only once. |
| *invalid Client ID* | You may have copied the secret, or missed a character. The Client ID has 32 characters. |
| The address bar shows only part of the address | Click inside it, select everything, then copy. |
| Signing in with a different Spotify account fails | Add that account under **User Management** in your Spotify app. |

About every six months Spotify asks you to sign in again. Go to **More → Spotify → Reconnect** and repeat Part 2 only, leaving the Client ID empty.

## Invite your guests

In **More**, press **Show the QR code**. Guests can scan it from your screen, or you can print it: four small cards or one full page.

Guests must be on your Wi-Fi. Press **Add the Wi-Fi code** to get a card with two steps: join the Wi-Fi, then pick a song. The code is drawn in your browser. Your Wi-Fi password is never saved or sent anywhere.

![The card with the Wi-Fi code, the welcome page, the page guests see when the Jam is closed](docs/guests.jpg)

When the evening is over, turn off the switch at the top of **More**. Guests see that the Jam has ended, and their page comes back by itself when you turn it on again. The music keeps playing: to stop it too, press **Clear the Jam**.

## Something is not working

| Problem | Try this |
|---|---|
| No Sonos found | Check `SONOS_SUBNET`. In the Sonos app, look in the privacy and security settings and make sure UPnP is on. |
| Search works but nothing plays | Play something from Spotify inside the Sonos app. If that fails, [add Spotify there again](#add-spotify-to-sonos). |
| The music stops by itself | The same Spotify account is probably playing on another device. |
| Guests cannot open the page | They must be on the same Wi-Fi. Many routers keep "guest" networks separate from the rest of the house. |
| Spotify's own playlists do not show their songs | Spotify does not give that list to apps. You can still play them. |

## Privacy and safety

- There is no tracking and no cloud service. House Jam talks only to your speakers and to Spotify.
- The settings and the Spotify connection stay in the Docker volume on your computer. House Jam never sees your Spotify password.
- **Keep it on your home network.** Do not open port 8899 to the internet: it is made for people in your house, and it uses plain HTTP.
- After eight wrong PINs in five minutes, PIN entry is blocked for a few minutes.

## Build it yourself

The whole project is two files: [`app/main.go`](app/main.go) (standard library only) and [`app/index.html`](app/index.html).

```bash
docker build -t house-jam .
```

## Licence

Free to download, use, change and share for any **noncommercial** purpose, under the [PolyForm Noncommercial License 1.0.0](LICENSE.md). You may not sell it or use it for a business. Because of that limit it is "source available" rather than open source in the strict sense.

House Jam is an independent project. It is not affiliated with or endorsed by Sonos or Spotify, whose names belong to their owners.
