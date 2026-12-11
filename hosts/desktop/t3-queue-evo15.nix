# The bar's T3 queue (t3-queue, home/jbellavista/t3-queue.py) follows evo15's T3 server, the one the T3 desktop app
# here is paired with (modules/desktop/t3code.nix), instead of a local ~/.t3 server that desktop doesn't run. The feed
# and settling go over Tailscale Serve; tokens are issued on evo15 over SSH (only the server's machine can issue them),
# and clicking an entry opens the thread in the desktop app's evo15 environment.
{
  home-manager.users.jbellavista.xdg.configFile."t3-queue/server.json".text = builtins.toJSON {
    origin = "https://evo15.tail7fff6e.ts.net";
    ssh = "evo15";
  };
}
