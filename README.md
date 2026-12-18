# Maarten's Media Manager (MMM)

Setup to organize and manage media files with ease. Integrates the following tools:

- [Jellyfin](https://jellyfin.org/) for media streaming.
- [Scryer](https://www.scryer.media/scryer) for movie, TV show, request and indexer management.
- [qBittorrent](https://www.qbittorrent.org/) for torrent downloading.
- [SABnzbd](https://sabnzbd.org/) for usenet downloading.
- [Discover](discover/README.md) for automatic show recommendations in a size-capped pool.

## Prerequisites

- Docker and Docker Compose installed on your system.
- A media server setup (e.g., NAS, dedicated server, etc.).
- Basic knowledge of Docker and command line operations.

## Installation

1. Clone this repository to your local machine:

   ```bash
   git clone https://github.com/maartenpeels/mmm.git
   ```

2. Navigate to the project directory:

   ```bash
   cd mmm
   ```

3. Create the necessary directories for persistent storage:

   ```bash
   mkdir -p config/{jellyfin,scryer,sabnzbd,qbittorrent,discover} data/downloads data/media/{tv,movies}
   ```

4. Set the Discover API keys and quality profile as environment variables (see [Discover](discover/README.md)).

5. Start the services using Docker Compose:

   ```bash
   docker-compose up -d
   ```

6. Access the web interfaces of each service via your web browser to complete their individual setups.
