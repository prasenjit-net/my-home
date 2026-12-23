# my-home

Live dashboards, tasks, and an AI assistant with voice, for your Home Assistant.

## First start

1. Start the add-on and click **my-home** in the sidebar (or **Open web UI** on the add-on page). With no configuration yet it starts in **setup mode**: Home Assistant has already signed you in as an admin, so there is no code to enter.
2. Create the first my-home admin account and fill in the rest. The Home Assistant connection needs nothing: the add-on reaches Home Assistant through the Supervisor.
3. **Save and start my-home** writes the settings to the add-on's data folder and starts the app. The page then reloads into it, already signed in as your Home Assistant user. The account you just made is for opening my-home outside the sidebar.

Later, admins change everything except the Home Assistant connection and the port in **Settings › Configuration**. **Save and restart** applies the changes in a few seconds.

## Who is signed in

From the sidebar, my-home signs you in as the Home Assistant user you are signed in to Home Assistant as: there is no my-home sign-in, and no sign-out, which is Home Assistant's. Only Home Assistant's admins see my-home in the sidebar, so each of them is a my-home admin there. They don't appear under **Settings › Users**, which lists my-home's own accounts.

Anywhere else, such as the host port below, you sign in with a my-home account.

## Using my-home outside the sidebar

For a wall tablet, or a browser that isn't signed in to Home Assistant, give the add-on a host port on its **Network** tab and open `http://<your Home Assistant address>:<that port>`. Nothing is published until you do. If my-home hasn't been set up yet, that address asks for a setup code, which the add-on's **Log** tab shows (or set **setup_code** on the **Configuration** tab, at least 8 characters).

## Where things live

Settings, keys, and the database are in the add-on's own data folder, which Home Assistant's backups include. Backups stop the add-on briefly, so the database is copied consistently. Back up and restore my-home there, under **Settings › System › Backups**: the add-on leaves out my-home's own **Backup** page, so the two can't overwrite each other.

## Network

The app always listens on 8080 inside the add-on. The **Network** tab sets the host port for use outside the sidebar.

## Start on boot and the watchdog

Turn on **Start on boot** and **Watchdog** on the add-on's **Info** tab. The watchdog restarts my-home if it stops answering. **Auto update** installs new versions when they are released.
