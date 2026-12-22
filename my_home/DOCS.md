# my-home

Live dashboards, tasks, and an AI assistant with voice, for your Home Assistant.

## First start

1. Start the add-on. With no configuration yet it starts in **setup mode** and prints a setup code to the **Log** tab, such as `K7QF-9XPD`. To choose the code yourself, set **setup_code** on the **Configuration** tab (at least 8 characters).
2. Open `http://<your Home Assistant address>:8080`. The port is the one on the add-on's **Network** tab.
3. Enter the setup code, create the first admin account, and fill in the rest. The Home Assistant connection needs nothing: the add-on reaches Home Assistant through the Supervisor.
4. **Save and start my-home** writes the settings to the add-on's data folder and starts the app. The page then takes you to it.

## Where things live

Settings, keys, and the database are in the add-on's own data folder, which backups include. Backups stop the add-on briefly, so the database is copied consistently.

## Network

Change the port on the **Network** tab. The app always listens on 8080 inside the add-on.

## Start on boot and the watchdog

Turn on **Start on boot** and **Watchdog** on the add-on's **Info** tab. The watchdog restarts my-home if it stops answering. **Auto update** installs new versions when they are released.
