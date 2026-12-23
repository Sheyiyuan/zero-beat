---
name: git-change-summary
description: 汇总指定日期范围内 Git 分支或目录的提交、净文件改动及测试文件变化，用于周报、迭代总结或交付记录。
---

# Git 变更汇总

使用 Python 3 和 Git 执行本目录下的 [git_change_summary.py](scripts/git_change_summary.py)。指定开始和结束日期，脚本输出 JSON。

```bash
python3 scripts/git_change_summary.py --repo /path/to/repository \
  --since 2026-03-02 --until 2026-03-08 --ref HEAD --timezone +0000
```

不带 `--path` 时覆盖整个 Git 仓库，包含从仓库子目录启动的情形。显式指定 `--path` 时，路径相对 `--repo` 或当前目录解析。日期格式为 `YYYY-MM-DD`，两天都纳入区间，默认时区偏移为 `+0800`。建议按报告的口径显式传入时区。Git 日志筛选使用提交时间，日期明细沿用 Git 短格式作者日期。作者日期的时区和报告时区存在差异时，明细日期可能落在报告区间以外。

输出包含相关记录总数、非合并提交、合并记录数、提交明细、净增删统计和两端基准提交。路径筛选后的记录遵循 Git 的历史简化规则。基线或结束提交缺失时脚本沿用零净统计的输出，应结合基线字段判断。测试变更沿用所选路径下 `test/` 和 `integration_test/` 的计数口径，其他目录命名可另用 Git 核对。

写报告前复核重要提交的文件和差异。提交数、行数和标题不能单独证明功能完成、测试通过、审批或发布状态。分享结果前按读者和授权范围处理作者身份及提交标题。
