- The agent template `learner` (`agent-admin create learner --template
  learner`): once a day it reads the activities that ended, with their
  reports and your feedback, and proposes what held up as learnings for
  you to approve. It is advisory and changes nothing; its permissions
  are read-only, in `diagnostics`.
- The server `knowledge` proposes each outcome once: `propose` refuses
  an activity another learning already rests on, and `outcomes` names
  that learning.
