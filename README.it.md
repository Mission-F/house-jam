<p align="center"><img src="docs/icon.png" width="96" alt="Icona di House Jam"></p>

<h1 align="center">House Jam</h1>

**La coda Spotify condivisa per i tuoi Sonos. Gli ospiti inquadrano un QR e scelgono la prossima canzone: niente app, niente account.**
Tu comandi tutto dal telefono. Gira in casa, su un NAS o su qualsiasi computer con Docker, e usa circa **15 MB di RAM**.

*[Read in English](README.md)*

![House Jam: il player di chi ospita, quello di un ospite, le impostazioni](docs/overview.jpg)

**[Installa](#installa)** · **[Collega il tuo Spotify](#collega-il-tuo-spotify)** · **[Invita gli ospiti](#invita-gli-ospiti)** · **[Problemi](#qualcosa-non-funziona)**

## Che cosa fa

**Gli ospiti** aprono una pagina web e, se vogliono, scrivono il loro nome. Cercano una canzone e scelgono *Aggiungi in coda* o *Aggiungi in fondo*. Tutti vedono chi ha scelto cosa.

**Tu**, con un PIN, hai anche:

- play, pausa, avanti, uno slider per spostarsi nella canzone, volume preciso e scelta della cassa;
- le tue playlist, i brani che ti piacciono, gli album e le playlist più note di Spotify;
- il controllo della coda: togli una canzone, svuota la coda o azzera tutta la Jam;
- un interruttore che chiude la Jam agli ospiti quando la serata finisce;
- i cartellini da stampare con il QR e, se vuoi, un secondo codice per il Wi-Fi;
- due temi e cinque combinazioni di colori, che cambiano per tutti con un tocco.

Le richieste suonano sempre prima della tua playlist, che poi riprende. L'app è in italiano sui telefoni in italiano, in inglese sugli altri. Puoi aggiungerla alla schermata Home.

### Pensata per il telefono, iPhone Duo compreso

House Jam nasce per il telefono: pulsanti grandi, uso con una mano, nessuno zoom involontario. È ottimizzata anche per **iPhone Duo**. Da chiuso lascia liberi i comandi sulla destra. Da aperto il player resta a sinistra mentre cerchi o scorri a destra. Tablet e computer hanno la stessa disposizione a due colonne.

![House Jam su iPhone Duo aperto](docs/duo.jpg)

![Le cinque combinazioni di colori](docs/colours.jpg)

## Che cosa serve

- Una o più casse **Sonos**.
- **Spotify Premium**, aggiunto come servizio nell'app Sonos. Se dall'app Sonos riesci già a far suonare Spotify, sei a posto. Altrimenti [aggiungilo ora](#aggiungi-spotify-a-sonos).
- Un computer sempre acceso con **Docker**: un NAS, un mini PC, un Raspberry Pi. Deve stare sulla stessa rete delle casse.

## Aggiungi Spotify a Sonos

Salta questa parte se dall'app Sonos riesci già a far suonare Spotify. Altrimenti si fa una volta sola, dal telefono:

1. Apri l'app **Sonos** e tocca l'icona **Account**.
2. Tocca **Servizi di contenuti** (*Content Services*), poi **Aggiungi servizio di contenuti** (*Add Content Service*).
3. Scegli **Spotify** e tocca **Aggiungi a Sonos** (*Add to Sonos*).
4. Segui i passaggi sullo schermo e accedi con il tuo account Premium.
5. Fai la prova: fai partire un brano di Spotify dall'app Sonos. Se lo senti, hai finito.

I nomi in italiano possono essere un po' diversi a seconda della versione dell'app. Se qualcosa non corrisponde, c'è la [guida di Sonos](https://support.sonos.com/en/article/add-a-content-service-to-sonos) (in inglese).

**Perché serve?** House Jam non trasmette musica. Dice alla cassa quale brano suonare, e la cassa lo prende direttamente da Spotify. Per questo House Jam è così leggera, e per questo la cassa ha bisogno del suo collegamento a Spotify.

## Installa

1. Copia [`compose.yaml`](compose.yaml) su quel computer e cambia due righe:

   | Voce | Che cosa scrivere |
   |---|---|
   | `ADMIN_PIN` | Un PIN a tua scelta. House Jam non parte finché non lo cambi. |
   | `SONOS_SUBNET` | La tua rete di casa. Se l'indirizzo della cassa è `192.168.1.23` scrivi `192.168.1.0/24`. Se è `192.168.0.23` scrivi `192.168.0.0/24`. L'app Sonos mostra l'indirizzo nelle informazioni sul sistema. |

2. Avvialo:

   ```bash
   docker compose up -d
   ```

3. Dal telefono o dal computer apri `http://INDIRIZZO-DI-QUEL-COMPUTER:8899`, tocca **Admin** e scrivi il PIN.

**Su TrueNAS:** App → Scopri applicazioni → ⋮ → Installa tramite YAML, e incolla lo stesso file.

C'è una voce facoltativa, `PUBLIC_URL`: l'indirizzo scritto nel QR. Se manca, il QR usa l'indirizzo con cui hai aperto la pagina.

## Collega il tuo Spotify

House Jam cerca le canzoni con il tuo account Spotify. Per farlo, Spotify ti chiede di creare una piccola "app" gratuita. È solo un modulo da compilare: **si fa una volta sola e ci vogliono circa cinque minuti**. Dal computer è più comodo che dal telefono, perché dovrai copiare e incollare.

### Parte 1: prendi il Client ID

1. Vai su **[developer.spotify.com/dashboard](https://developer.spotify.com/dashboard)** ed entra con il tuo solito account Spotify, quello Premium. Se ti chiede di accettare i termini, accettali.
2. Premi **Create app** e compila il modulo:

   | Campo | Che cosa scrivere |
   |---|---|
   | App name | `House Jam` (va bene qualsiasi nome) |
   | App description | `Musica in casa` (va bene qualsiasi testo) |
   | Redirect URI | Copia questa riga esattamente: `http://127.0.0.1:8899/callback` |

   Se il modulo ti chiede anche quale API vuoi usare, scegli **Web API**.
3. Accetta i termini e premi **Save**.
4. Si apre la pagina della tua nuova app. Copia il **Client ID**: è un codice di 32 lettere e numeri. Il Client Secret **non** serve.

> [!IMPORTANT]
> Lascia il Redirect URI esattamente com'è scritto qui. Non metterci l'indirizzo del NAS e non cambiare `127.0.0.1` in `localhost`: Spotify lo rifiuterebbe.

### Parte 2: collegalo a House Jam

<img src="docs/spotify.jpg" width="300" align="right" alt="La sezione Spotify di House Jam">

1. In House Jam, da admin, apri **Altro** e scendi fino a **Spotify**.
2. Incolla il codice in **Client ID** e premi **Accedi con Spotify**.
3. Si apre una pagina di Spotify. Premi **Accetta**.
4. A questo punto il browser dice che **la pagina non si apre**. *È normale: ha funzionato.* Quello che ti serve è nella barra degli indirizzi, in alto.
5. Copia **tutto l'indirizzo** dalla barra. Comincia con `http://127.0.0.1:8899/callback?code=`
6. Torna in House Jam, incollalo nell'ultima casella e premi **Fine**.

Compare *Spotify collegato*. Apri **Cerca**, prova una canzone e sei pronto.

<br clear="right">

### Se qui qualcosa va storto

| Che cosa vedi | Che cosa fare |
|---|---|
| `INVALID_CLIENT: Invalid redirect URI` | Il Redirect URI nella tua app Spotify è diverso. Apri l'app nella dashboard, modificala, incolla `http://127.0.0.1:8899/callback` e salva. |
| *indirizzo non valido o scaduto* | Premi di nuovo **Accedi con Spotify** e copia il nuovo indirizzo. Ognuno vale una volta sola. |
| *Client ID non valido* | Forse hai copiato il secret, o manca un carattere. Il Client ID ha 32 caratteri. |
| La barra mostra solo un pezzo dell'indirizzo | Cliccaci dentro, seleziona tutto e poi copia. |
| L'accesso con un altro account Spotify non riesce | Aggiungi quell'account in **User Management**, nella tua app Spotify. |

Circa ogni sei mesi Spotify chiede di rifare l'accesso. Vai in **Altro → Spotify → Ricollega** e ripeti solo la Parte 2, lasciando vuoto il Client ID.

## Invita gli ospiti

In **Altro** premi **Mostra il QR**. Gli ospiti possono inquadrarlo dal tuo schermo, oppure lo stampi: quattro cartellini piccoli o un foglio intero.

Gli ospiti devono essere sul tuo Wi-Fi. Premi **Aggiungi il QR del Wi-Fi** per avere un cartellino in due passi: entra nel Wi-Fi, poi scegli la canzone. Il codice viene disegnato nel tuo browser. La password del Wi-Fi non viene mai salvata né inviata.

![Il cartellino con il QR del Wi-Fi, il benvenuto, la pagina che gli ospiti vedono quando la Jam è chiusa](docs/guests.jpg)

A fine serata spegni l'interruttore in cima ad **Altro**. Gli ospiti vedono che la Jam è terminata, e la loro pagina si riaccende da sola quando la riapri. La musica continua: per fermare anche quella premi **Azzera la Jam**.

## Qualcosa non funziona

| Problema | Prova così |
|---|---|
| Nessun Sonos trovato | Controlla `SONOS_SUBNET`. Nell'app Sonos guarda le impostazioni di privacy e sicurezza e verifica che UPnP sia attivo. |
| La ricerca funziona ma non suona nulla | Fai partire qualcosa da Spotify dentro l'app Sonos. Se non va, [aggiungi di nuovo Spotify](#aggiungi-spotify-a-sonos). |
| La musica si ferma da sola | Probabilmente lo stesso account Spotify sta suonando su un altro dispositivo. |
| Gli ospiti non aprono la pagina | Devono essere sullo stesso Wi-Fi. Molti router tengono la rete "ospiti" separata dal resto della casa. |
| Le playlist di Spotify non mostrano i brani | Spotify non dà quell'elenco alle app. Puoi comunque farle partire. |

## Privacy e sicurezza

- Nessun tracciamento e nessun servizio cloud. House Jam parla solo con le tue casse e con Spotify.
- Le impostazioni e il collegamento a Spotify restano nel volume Docker sul tuo computer. House Jam non vede mai la tua password di Spotify.
- **Tienilo sulla rete di casa.** Non aprire la porta 8899 verso internet: è pensato per chi è in casa tua e usa HTTP semplice.
- Dopo otto PIN sbagliati in cinque minuti, l'accesso con il PIN si blocca per qualche minuto.

## Compilalo da te

Tutto il progetto è in due file: [`app/main.go`](app/main.go) (solo libreria standard) e [`app/index.html`](app/index.html).

```bash
docker build -t house-jam .
```

## Licenza

Si può scaricare, usare, modificare e condividere liberamente per qualsiasi scopo **non commerciale**, con la [PolyForm Noncommercial License 1.0.0](LICENSE.md). Non si può vendere né usare per un'attività commerciale. Per questo limite è "source available" più che open source in senso stretto.

House Jam è un progetto indipendente. Non è affiliato a Sonos o Spotify né approvato da loro: i nomi appartengono ai rispettivi proprietari.
