package agent

import (
	"os/exec"

	"cove/internal/process"
	"cove/internal/procstats"
)

type agentProcess struct {
	*exec.Cmd
	group       processGroup
	statsLabels procstats.Labels
	statsHandle *procstats.Handle
}

func newAgentProcess(cmd *exec.Cmd) *agentProcess {
	process.HideConsoleWindow(cmd)
	return &agentProcess{Cmd: cmd}
}

func (p *agentProcess) Start() error {
	if p.Cancel != nil {
		p.Cancel = p.kill
	}
	if err := p.startGroup(); err != nil {
		return err
	}
	if p.statsLabels.Kind != "" && procstats.Enabled() {
		p.statsHandle = procstats.Default.Register(p.Process.Pid, p.Process.Pid, p.statsLabels)
	}
	return nil
}

func (p *agentProcess) Wait() error {
	defer p.releaseGroup()
	err := p.Cmd.Wait()
	p.statsHandle.Finish(p.ProcessState)
	return err
}

func (p *agentProcess) Run() error {
	if err := p.Start(); err != nil {
		return err
	}
	return p.Wait()
}
