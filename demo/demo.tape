# Regenerate the README demo:
#   vhs demo/demo.tape
# Uses synthetic logs from tools/demodata, never your own.

Output demo/demo.gif

Require go

Set Shell "bash"
Set FontSize 15
Set Width 1400
Set Height 860
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 45ms

Hide
Type "export HOME=/tmp/agentroi-demo XDG_CONFIG_HOME= XDG_CACHE_HOME= LANG=en_US.UTF-8 PS1='> ' && rm -rf $HOME && go run ./tools/demodata $HOME && go build -o /tmp/agentroi-bin/agentroi . && export PATH=/tmp/agentroi-bin:$PATH && clear"
Enter
Wait@120s
Show

Type "agentroi"
Sleep 400ms
Enter
Wait
Sleep 5s

Type "agentroi set claude=max-5x copilot=pro"
Sleep 400ms
Enter
Wait
Sleep 1500ms
Type "clear"
Enter

Type "agentroi"
Sleep 400ms
Enter
Wait
Sleep 7s

Type "clear"
Enter
Type "agentroi --lang ja --plan claude=ultra"
Sleep 400ms
Enter
Wait
Sleep 6s
